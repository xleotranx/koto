package detect

import (
	"unicode"
)

// DiffKind marks whether a span was kept, added, or deleted.
type DiffKind int

const (
	DiffEqual DiffKind = iota
	DiffAdd
	DiffDel
)

// DiffSpan represents one contiguous token in a word-level diff.
type DiffSpan struct {
	Kind DiffKind
	Text string
}

type token struct {
	start int
	end   int
}

const maxMyersDist = 512

// WordDiff computes a readable token-level diff between before and after.
func WordDiff(before, after string) []DiffSpan {
	if before == after {
		if before == "" {
			return nil
		}
		return []DiffSpan{{Kind: DiffEqual, Text: before}}
	}
	if before == "" {
		return []DiffSpan{{Kind: DiffAdd, Text: after}}
	}
	if after == "" {
		return []DiffSpan{{Kind: DiffDel, Text: before}}
	}

	a := tokenizeOffsets(before)
	b := tokenizeOffsets(after)
	n, m := len(a), len(b)
	if n == 0 && m == 0 {
		return nil
	}

	// Trim common prefix and suffix tokens in O(prefix+suffix).
	prefix := 0
	for prefix < n && prefix < m && before[a[prefix].start:a[prefix].end] == after[b[prefix].start:b[prefix].end] {
		prefix++
	}
	suffix := 0
	for suffix < n-prefix && suffix < m-prefix &&
		before[a[n-1-suffix].start:a[n-1-suffix].end] == after[b[m-1-suffix].start:b[m-1-suffix].end] {
		suffix++
	}

	var out []DiffSpan
	if prefix > 0 {
		out = append(out, DiffSpan{Kind: DiffEqual, Text: before[:a[prefix-1].end]})
	}

	midA := a[prefix : n-suffix]
	midB := b[prefix : m-suffix]
	if len(midA) == 0 && len(midB) > 0 {
		out = append(out, DiffSpan{Kind: DiffAdd, Text: after[midB[0].start:midB[len(midB)-1].end]})
	} else if len(midB) == 0 && len(midA) > 0 {
		out = append(out, DiffSpan{Kind: DiffDel, Text: before[midA[0].start:midA[len(midA)-1].end]})
	} else if len(midA) > 0 && len(midB) > 0 {
		mid := myersDiff(before, after, midA, midB)
		out = append(out, mid...)
	}

	if suffix > 0 {
		out = append(out, DiffSpan{Kind: DiffEqual, Text: before[a[n-suffix].start:]})
	}
	return out
}

func myersDiff(before, after string, a, b []token) []DiffSpan {
	n, m := len(a), len(b)
	maxD := min(n+m, maxMyersDist)
	offset := maxD
	size := 2*maxD + 1
	v := make([]int, size)
	trace := make([][]int, 0, min(maxD+1, 32))

	found := false
	for d := 0; d <= maxD; d++ {
		snap := make([]int, 2*d+1)
		copy(snap, v[offset-d:offset+d+1])
		trace = append(trace, snap)
		for k := -d; k <= d; k += 2 {
			var x int
			if k == -d || (k != d && v[offset+k-1] < v[offset+k+1]) {
				x = v[offset+k+1]
			} else {
				x = v[offset+k-1] + 1
			}
			y := x - k
			for x < n && y < m && before[a[x].start:a[x].end] == after[b[y].start:b[y].end] {
				x++
				y++
			}
			v[offset+k] = x
			if x >= n && y >= m {
				found = true
				break
			}
		}
		if found {
			break
		}
	}

	if !found {
		return []DiffSpan{
			{Kind: DiffDel, Text: before[a[0].start:a[n-1].end]},
			{Kind: DiffAdd, Text: after[b[0].start:b[m-1].end]},
		}
	}

	// Backtrack edit ranges without allocating per-token strings.
	type rawOp struct {
		kind DiffKind
		idx  int
	}
	ops := make([]rawOp, 0, n+m)
	x, y := n, m
	for d := len(trace) - 1; d >= 0; d-- {
		snap := trace[d]
		k := x - y
		var prevK int
		if d == 0 {
			prevK = 0
		} else if k == -d || (k != d && snap[k-1+d] < snap[k+1+d]) {
			prevK = k + 1
		} else {
			prevK = k - 1
		}
		var prevX int
		if d == 0 {
			prevX = 0
		} else {
			prevX = snap[prevK+d]
		}
		prevY := prevX - prevK
		for x > prevX && y > prevY {
			x--
			y--
			ops = append(ops, rawOp{kind: DiffEqual, idx: x})
		}
		if d > 0 {
			if x == prevX {
				y--
				ops = append(ops, rawOp{kind: DiffAdd, idx: y})
			} else {
				x--
				ops = append(ops, rawOp{kind: DiffDel, idx: x})
			}
		}
	}

	// Reverse into forward order and emit contiguous slices directly from before/after.
	var merged []DiffSpan
	for i := len(ops) - 1; i >= 0; {
		kind := ops[i].kind
		first := ops[i].idx
		last := first
		i--
		for i >= 0 && ops[i].kind == kind {
			last = ops[i].idx
			i--
		}
		var txt string
		if kind == DiffAdd {
			txt = after[b[first].start:b[last].end]
		} else {
			txt = before[a[first].start:a[last].end]
		}
		merged = append(merged, DiffSpan{Kind: kind, Text: txt})
	}
	return merged
}

// tokenizeOffsets splits s into whitespace and non-whitespace runs without allocating strings.
func tokenizeOffsets(s string) []token {
	if s == "" {
		return nil
	}
	tokens := make([]token, 0, max(4, len(s)/6))
	start := 0
	isSpace := false
	first := true
	for i, r := range s {
		sp := unicode.IsSpace(r)
		if first {
			isSpace = sp
			first = false
			continue
		}
		if sp != isSpace {
			tokens = append(tokens, token{start: start, end: i})
			start = i
			isSpace = sp
		}
	}
	tokens = append(tokens, token{start: start, end: len(s)})
	return tokens
}
