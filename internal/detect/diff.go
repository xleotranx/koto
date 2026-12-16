package detect

import (
	"strings"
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

// WordDiff computes a readable token-level diff between before and after.
func WordDiff(before, after string) []DiffSpan {
	a := tokenize(before)
	b := tokenize(after)
	if len(a) == 0 && len(b) == 0 {
		return nil
	}
	// Guard memory/time for huge inputs by falling back to line-level or simple replacement.
	if len(a)*len(b) > 160000 {
		return []DiffSpan{
			{Kind: DiffDel, Text: before},
			{Kind: DiffAdd, Text: after},
		}
	}

	n, m := len(a), len(b)
	dp := make([][]int, n+1)
	for i := range dp {
		dp[i] = make([]int, m+1)
	}
	for i := n - 1; i >= 0; i-- {
		for j := m - 1; j >= 0; j-- {
			if a[i] == b[j] {
				dp[i][j] = dp[i+1][j+1] + 1
			} else if dp[i+1][j] >= dp[i][j+1] {
				dp[i][j] = dp[i+1][j]
			} else {
				dp[i][j] = dp[i][j+1]
			}
		}
	}

	var raw []DiffSpan
	i, j := 0, 0
	for i < n && j < m {
		switch {
		case a[i] == b[j]:
			raw = append(raw, DiffSpan{Kind: DiffEqual, Text: a[i]})
			i++
			j++
		case dp[i+1][j] >= dp[i][j+1]:
			raw = append(raw, DiffSpan{Kind: DiffDel, Text: a[i]})
			i++
		default:
			raw = append(raw, DiffSpan{Kind: DiffAdd, Text: b[j]})
			j++
		}
	}
	for i < n {
		raw = append(raw, DiffSpan{Kind: DiffDel, Text: a[i]})
		i++
	}
	for j < m {
		raw = append(raw, DiffSpan{Kind: DiffAdd, Text: b[j]})
		j++
	}

	// Coalesce adjacent spans of the same kind.
	var merged []DiffSpan
	for _, s := range raw {
		if len(merged) > 0 && merged[len(merged)-1].Kind == s.Kind {
			merged[len(merged)-1].Text += s.Text
			continue
		}
		merged = append(merged, s)
	}
	return merged
}

func tokenize(s string) []string {
	if s == "" {
		return nil
	}
	var tokens []string
	var buf strings.Builder
	isSpace := false
	flush := func() {
		if buf.Len() > 0 {
			tokens = append(tokens, buf.String())
			buf.Reset()
		}
	}
	for _, r := range s {
		sp := unicode.IsSpace(r)
		if buf.Len() > 0 && sp != isSpace {
			flush()
		}
		isSpace = sp
		buf.WriteRune(r)
	}
	flush()
	return tokens
}
