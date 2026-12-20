// Package detect provides 0ms proactive context detectors and word-level diffs.
package detect

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/url"
	"regexp"
	"slices"
	"sort"
	"strings"
	"time"
	"unicode"
	"unsafe"

	"koto/internal/contract/proactive"
)

var (
	reFileLine = regexp.MustCompile(`^((?:[A-Za-z]:[\\/])?[~.\\/A-Za-z0-9_\- ]+\.[A-Za-z0-9]{1,8})(?::(\d+))?(?::\d+)?$`)
	reDateTime = regexp.MustCompile(`(?i)\b(today|tomorrow|monday|tuesday|wednesday|thursday|friday|saturday|sunday|next week|\d{4}-\d{2}-\d{2}|\d{1,2}(:\d{2})?\s?(am|pm))\b`)
)

var trackingParams = map[string]bool{
	"utm_source": true, "utm_medium": true, "utm_campaign": true,
	"utm_term": true, "utm_content": true, "utm_id": true,
	"fbclid": true, "gclid": true, "dclid": true, "msclkid": true,
	"mc_cid": true, "mc_eid": true, "igshid": true, "si": true,
	"ref": true, "ref_src": true, "spm": true, "_hsenc": true, "_hsmi": true,
}

// Suggest runs on the UI thread whenever the text changes, so what reads the
// whole text stops at a size that stays fast.
const (
	maxParseBytes   = 1 << 20  // JSON and Base64 text worth parsing
	codeHeadBytes   = 16 << 10 // how much of the text is searched for code
	maxSortBytes    = 10000    // maximum text size for sort & dedupe lines
	maxJSONDepth    = 10000    // matches encoding/json maxNestingDepth
)

// Suggest inspects sel and returns ranked proactive suggestions.
func Suggest(sel proactive.SelectionContext) []proactive.Suggestion {
	text := strings.TrimSpace(sel.Text)
	if text == "" {
		return nil
	}

	var out []proactive.Suggestion

	// 0. Inline 0 ms answers (Unix timestamp, timezone, units, hex color, math)
	out = append(out, inlineSuggestions(text)...)

	// 1. JSON Format / Minify (0ms deterministic)
	if isJSON(text) {
		out = append(out,
			proactive.Suggestion{
				ActionID: "local-json-format",
				Title:    "Format JSON",
				Subtitle: "Pretty-print with 2-space indent · 0ms",
				Badge:    "Instant",
				Kind:     proactive.ActionLocal,
				Score:    98,
				RunLocal: func(context.Context, proactive.SelectionContext) (string, error) {
					return formatJSON(text)
				},
			},
			proactive.Suggestion{
				ActionID: "local-json-minify",
				Title:    "Minify JSON",
				Subtitle: "Compact single-line JSON · 0ms",
				Badge:    "Instant",
				Kind:     proactive.ActionLocal,
				Score:    76,
				RunLocal: func(context.Context, proactive.SelectionContext) (string, error) {
					return minifyJSON(text)
				},
			},
		)
	}

	// 2. Clean Tracking URL (0ms deterministic)
	if cleaned, subtitle, ok := tryCleanURL(text); ok {
		out = append(out, proactive.Suggestion{
			ActionID: "local-clean-url",
			Title:    "Clean Tracking URL",
			Subtitle: subtitle,
			Badge:    "Instant",
			Kind:     proactive.ActionLocal,
			Score:    97,
			RunLocal: func(context.Context, proactive.SelectionContext) (string, error) {
				return cleaned, nil
			},
		})
	}

	// 3. JWT / Base64 Decode (0ms deterministic)
	if decoded, label, subtitle, ok := tryDecodeToken(text); ok {
		out = append(out, proactive.Suggestion{
			ActionID: "local-decode-token",
			Title:    label,
			Subtitle: subtitle,
			Badge:    "Instant",
			Kind:     proactive.ActionLocal,
			Score:    95,
			RunLocal: func(context.Context, proactive.SelectionContext) (string, error) {
				return decoded, nil
			},
		})
	}

	// 4. File:line Living OS Action + Agent Read File
	if path, line, ok := FilePath(text); ok {
		out = append(out,
			proactive.Suggestion{
				ActionID: "os-open-path",
				Title:    "Open File Path",
				Subtitle: text,
				Badge:    "Living Action",
				Kind:     proactive.ActionOS,
				Score:    92,
				FilePath: path,
				FileLine: line,
			},
			proactive.Suggestion{
				ActionID: "proactive-agent",
				Title:    "Inspect File with Agent",
				Subtitle: "PiG reads lines around this reference & explains/diagrams",
				Badge:    "PiG Agent",
				Kind:     proactive.ActionAgent,
				Score:    89,
			},
		)
	}

	// 4b. Web URL -> Fetch & Act with PiG Agent (prefix check first so huge non-URLs reject in O(1))
	if hasHTTPPrefix(text) && !strings.ContainsAny(text, " \n\r\t") {
		out = append(out, proactive.Suggestion{
			ActionID: "proactive-agent",
			Title:    "Fetch & Act (Agent)",
			Subtitle: "PiG fetches this page and builds summary, table, or checklist",
			Badge:    "PiG Agent",
			Kind:     proactive.ActionAgent,
			Score:    91,
		})
	}

	// 5. Meeting / Date-Time -> Add to Calendar Living Action
	if len(text) <= 420 && reDateTime.MatchString(text) {
		out = append(out, proactive.Suggestion{
			ActionID: "calendar-event",
			Title:    "Add to Calendar",
			Subtitle: "Extract date, time & title for 1-click Calendar event",
			Badge:    "Living Action",
			Kind:     proactive.ActionOS,
			Score:    90,
		})
	}

	// 6 & 7. Zero-alloc streaming line inspection for table & checklist detection.
	lineCount, tabular, lines := inspectLines(text, maxSortBytes)
	if tabular {
		out = append(out, proactive.Suggestion{
			ActionID: "magic-table",
			Title:    "Interactive Table",
			Subtitle: "Sortable Magic Ink table & CSV export",
			Badge:    "Magic Ink",
			Kind:     proactive.ActionMagicInk,
			Score:    87,
		})
	}
	if lineCount >= 2 {
		out = append(out, proactive.Suggestion{
			ActionID: "magic-checklist",
			Title:    "Interactive Checklist",
			Subtitle: "Turn lines into clickable Magic Ink tasks",
			Badge:    "Magic Ink",
			Kind:     proactive.ActionMagicInk,
			Score:    83,
		})
	}

	// 8. Code / Architecture -> Visual Diagram
	if looksCodeLike(text[:min(len(text), codeHeadBytes)]) {
		out = append(out, proactive.Suggestion{
			ActionID: "magic-diagram",
			Title:    "Visual Diagram",
			Subtitle: "Render interactive SVG flow / structure diagram",
			Badge:    "Magic Ink",
			Kind:     proactive.ActionMagicInk,
			Score:    81,
		})
	}

	// 9. Sort & Dedupe Lines (0ms) when >= 3 lines
	if len(lines) >= 3 && len(text) <= maxSortBytes {
		sorted := sortDedupeLines(lines)
		if sorted != text {
			out = append(out, proactive.Suggestion{
				ActionID: "local-sort-lines",
				Title:    "Sort & Dedupe Lines",
				Subtitle: "Alphabetical unique lines · 0ms",
				Badge:    "Instant",
				Kind:     proactive.ActionLocal,
				Score:    62,
				RunLocal: func(context.Context, proactive.SelectionContext) (string, error) {
					return sorted, nil
				},
			})
		}
	}

	sort.SliceStable(out, func(i, j int) bool {
		return out[i].Score > out[j].Score
	})
	return out
}

func hasHTTPPrefix(s string) bool {
	return (len(s) >= 7 && s[0] == 'h' && s[1] == 't' && s[2] == 't' && s[3] == 'p' &&
		((s[4] == ':' && s[5] == '/' && s[6] == '/') ||
			(len(s) >= 8 && s[4] == 's' && s[5] == ':' && s[6] == '/' && s[7] == '/')))
}

func isJSON(s string) bool {
	if len(s) < 2 || len(s) > maxParseBytes {
		return false
	}
	first, last := s[0], s[len(s)-1]
	if (first != '{' || last != '}') && (first != '[' || last != ']') {
		return false
	}
	return validJSONString(s)
}

// validJSONString validates RFC 8259 JSON directly on a string with zero allocations.
func validJSONString(s string) bool {
	p := jsonParser{s: s}
	p.skipWS()
	if !p.parseValue(0) {
		return false
	}
	p.skipWS()
	return p.pos == len(s)
}

type jsonParser struct {
	s   string
	pos int
}

func (p *jsonParser) skipWS() {
	s := p.s
	i := p.pos
	n := len(s)
	for i < n {
		switch s[i] {
		case ' ', '\t', '\r', '\n':
			i++
		default:
			p.pos = i
			return
		}
	}
	p.pos = i
}

func (p *jsonParser) parseValue(depth int) bool {
	if depth >= maxJSONDepth || p.pos >= len(p.s) {
		return false
	}
	switch p.s[p.pos] {
	case '{':
		return p.parseObject(depth + 1)
	case '[':
		return p.parseArray(depth + 1)
	case '"':
		return p.parseString()
	case 't':
		if len(p.s)-p.pos >= 4 && p.s[p.pos:p.pos+4] == "true" {
			p.pos += 4
			return true
		}
		return false
	case 'f':
		if len(p.s)-p.pos >= 5 && p.s[p.pos:p.pos+5] == "false" {
			p.pos += 5
			return true
		}
		return false
	case 'n':
		if len(p.s)-p.pos >= 4 && p.s[p.pos:p.pos+4] == "null" {
			p.pos += 4
			return true
		}
		return false
	case '-', '0', '1', '2', '3', '4', '5', '6', '7', '8', '9':
		return p.parseNumber()
	default:
		return false
	}
}

func (p *jsonParser) parseObject(depth int) bool {
	p.pos++ // '{'
	p.skipWS()
	if p.pos >= len(p.s) {
		return false
	}
	if p.s[p.pos] == '}' {
		p.pos++
		return true
	}
	for {
		if p.pos >= len(p.s) || p.s[p.pos] != '"' {
			return false
		}
		if !p.parseString() {
			return false
		}
		p.skipWS()
		if p.pos >= len(p.s) || p.s[p.pos] != ':' {
			return false
		}
		p.pos++
		p.skipWS()
		if !p.parseValue(depth) {
			return false
		}
		p.skipWS()
		if p.pos >= len(p.s) {
			return false
		}
		c := p.s[p.pos]
		if c == '}' {
			p.pos++
			return true
		}
		if c != ',' {
			return false
		}
		p.pos++
		p.skipWS()
	}
}

func (p *jsonParser) parseArray(depth int) bool {
	p.pos++ // '['
	p.skipWS()
	if p.pos >= len(p.s) {
		return false
	}
	if p.s[p.pos] == ']' {
		p.pos++
		return true
	}
	for {
		if !p.parseValue(depth) {
			return false
		}
		p.skipWS()
		if p.pos >= len(p.s) {
			return false
		}
		c := p.s[p.pos]
		if c == ']' {
			p.pos++
			return true
		}
		if c != ',' {
			return false
		}
		p.pos++
		p.skipWS()
	}
}

func (p *jsonParser) parseString() bool {
	s := p.s
	i := p.pos + 1 // skip opening '"'
	n := len(s)
	for i < n {
		c := s[i]
		if c == '"' {
			p.pos = i + 1
			return true
		}
		if c == '\\' {
			i++
			if i >= n {
				return false
			}
			switch s[i] {
			case '"', '\\', '/', 'b', 'f', 'n', 'r', 't':
				i++
			case 'u':
				if i+4 >= n {
					return false
				}
				if !isHexDigit(s[i+1]) || !isHexDigit(s[i+2]) || !isHexDigit(s[i+3]) || !isHexDigit(s[i+4]) {
					return false
				}
				i += 5
			default:
				return false
			}
			continue
		}
		if c < 0x20 {
			return false
		}
		i++
	}
	return false
}

func isHexDigit(c byte) bool {
	return (c >= '0' && c <= '9') || (c >= 'a' && c <= 'f') || (c >= 'A' && c <= 'F')
}

func (p *jsonParser) parseNumber() bool {
	s := p.s
	i := p.pos
	n := len(s)
	if s[i] == '-' {
		i++
		if i >= n {
			return false
		}
	}
	if s[i] == '0' {
		i++
	} else if s[i] >= '1' && s[i] <= '9' {
		i++
		for i < n && s[i] >= '0' && s[i] <= '9' {
			i++
		}
	} else {
		return false
	}
	if i < n && s[i] == '.' {
		i++
		if i >= n || s[i] < '0' || s[i] > '9' {
			return false
		}
		i++
		for i < n && s[i] >= '0' && s[i] <= '9' {
			i++
		}
	}
	if i < n && (s[i] == 'e' || s[i] == 'E') {
		i++
		if i < n && (s[i] == '+' || s[i] == '-') {
			i++
		}
		if i >= n || s[i] < '0' || s[i] > '9' {
			return false
		}
		i++
		for i < n && s[i] >= '0' && s[i] <= '9' {
			i++
		}
	}
	p.pos = i
	return true
}

func stringBytesRO(s string) []byte {
	return unsafe.Slice(unsafe.StringData(s), len(s))
}

// formatJSON and minifyJSON change only whitespace: decoding would round large
// numbers and reorder keys.
func formatJSON(s string) (string, error) {
	var b bytes.Buffer
	b.Grow(len(s) + len(s)/4)
	err := json.Indent(&b, stringBytesRO(s), "", "  ")
	return b.String(), err
}

func minifyJSON(s string) (string, error) {
	var b bytes.Buffer
	b.Grow(len(s))
	err := json.Compact(&b, stringBytesRO(s))
	return b.String(), err
}

func tryCleanURL(s string) (cleaned, subtitle string, ok bool) {
	if !hasHTTPPrefix(s) || strings.ContainsAny(s, " \n\r\t") {
		return "", "", false
	}
	u, err := url.Parse(s)
	if err != nil || u.Host == "" {
		return "", "", false
	}
	q := u.Query()
	removed := 0
	for k := range q {
		lk := strings.ToLower(k)
		if trackingParams[lk] || strings.HasPrefix(lk, "utm_") {
			q.Del(k)
			removed++
		}
	}
	if removed == 0 {
		return "", "", false
	}
	u.RawQuery = q.Encode()
	return u.String(), fmt.Sprintf("Removed %d tracking param(s) · 0ms", removed), true
}

func isBase64Byte(c byte) bool {
	return (c >= 'A' && c <= 'Z') || (c >= 'a' && c <= 'z') || (c >= '0' && c <= '9') || c == '+' || c == '/'
}

func tryDecodeToken(s string) (decoded, label, subtitle string, ok bool) {
	if len(s) < 12 || len(s) > maxParseBytes {
		return "", "", "", false
	}
	if !isBase64Byte(s[0]) && s[0] != '-' && s[0] != '_' {
		return "", "", "", false
	}
	if strings.ContainsAny(s, " \n\r\t") {
		return "", "", "", false
	}
	// Fast 3-part JWT check without allocating a split slice.
	if dot1 := strings.IndexByte(s, '.'); dot1 >= 8 {
		rest := s[dot1+1:]
		if dot2 := strings.IndexByte(rest, '.'); dot2 >= 8 && strings.IndexByte(rest[dot2+1:], '.') < 0 {
			p0, p1 := s[:dot1], rest[:dot2]
			hdr, err1 := base64.RawURLEncoding.DecodeString(p0)
			pld, err2 := base64.RawURLEncoding.DecodeString(p1)
			if err1 == nil && err2 == nil {
				var hObj map[string]any
				var pObj map[string]any
				if json.Unmarshal(hdr, &hObj) == nil && json.Unmarshal(pld, &pObj) == nil {
					var hPretty, pPretty bytes.Buffer
					hPretty.Grow(len(hdr) + len(hdr)/2)
					pPretty.Grow(len(pld) + len(pld)/2)
					_ = json.Indent(&hPretty, hdr, "", "  ")
					_ = json.Indent(&pPretty, pld, "", "  ")
					sub := "Decoded locally · 0ms"
					if expRaw, ok := pObj["exp"].(float64); ok && expRaw > 0 {
						expTime := time.Unix(int64(expRaw), 0)
						if time.Now().After(expTime) {
							sub = "Expired " + expTime.Format("2006-01-02 15:04") + " · 0ms"
						} else {
							sub = "Valid until " + expTime.Format("2006-01-02 15:04") + " · 0ms"
						}
					}
					return "Header:\n" + hPretty.String() + "\n\nPayload:\n" + pPretty.String(), "Decode JWT", sub, true
				}
			}
		}
	}
	if len(s)%4 == 0 && isBase64Byte(s[0]) && !strings.Contains(s, "://") {
		raw, err := base64.StdEncoding.DecodeString(s)
		if err == nil && len(raw) >= 4 && isPrintableUTF8(raw) {
			return string(raw), "Decode Base64", "Decoded locally · 0ms", true
		}
	}
	return "", "", "", false
}

func isPrintableUTF8(b []byte) bool {
	for _, r := range string(b) {
		if r == '\n' || r == '\r' || r == '\t' {
			continue
		}
		if r == unicode.ReplacementChar || !unicode.IsPrint(r) {
			return false
		}
	}
	return true
}

// FilePath returns the local file path and line number referenced by s, if any.
func FilePath(s string) (string, int, bool) {
	if len(s) > 260 || strings.ContainsAny(s, "\n\r") {
		return "", 0, false
	}
	m := reFileLine.FindStringSubmatch(s)
	if len(m) == 0 {
		return "", 0, false
	}
	path := m[1]
	if !isSinglePath(path) {
		return "", 0, false
	}
	line := 0
	if m[2] != "" {
		for _, ch := range m[2] {
			line = line*10 + int(ch-'0')
		}
	}
	return path, line, true
}

// isSinglePath tells a path from prose that mentions one. A path with spaces
// has to start like one.
func isSinglePath(p string) bool {
	if strings.HasPrefix(p, "-") {
		return false
	}
	hasDrive := len(p) >= 3 && ((p[0] >= 'A' && p[0] <= 'Z') || (p[0] >= 'a' && p[0] <= 'z')) &&
		p[1] == ':' && (p[2] == '\\' || p[2] == '/')
	if !strings.ContainsAny(p, `/\`) && !hasDrive {
		return false
	}
	if !strings.Contains(p, " ") {
		if hasDrive {
			return !strings.Contains(p[2:], ":")
		}
		return !strings.Contains(p, ":")
	}
	if hasDrive && strings.Contains(p[2:], ":") {
		return false
	}
	if !hasDrive && strings.Contains(p, ":") {
		return false
	}
	rooted := hasDrive
	for _, prefix := range []string{"/", "~/", "./", "../", `~\`, `.\`, `..\`} {
		rooted = rooted || strings.HasPrefix(p, prefix)
		if strings.Contains(p, " "+prefix) {
			return false
		}
	}
	return rooted
}

// inspectLines scans s without allocating a copy or split slice for large inputs.
// For inputs <= collectMaxBytes, it also returns the trimmed non-empty lines for sortDedupeLines.
func inspectLines(s string, collectMaxBytes int) (lineCount int, tabular bool, lines []string) {
	if strings.IndexByte(s, '\n') < 0 {
		if strings.TrimSpace(s) != "" {
			return 1, false, nil
		}
		return 0, false, nil
	}
	collect := len(s) <= collectMaxBytes
	rem := s
	scanned := 0
	var tabs, commas, pipes int
	hasDollar := false
	for {
		nl := strings.IndexByte(rem, '\n')
		var line string
		if nl < 0 {
			line = rem
		} else {
			line = rem[:nl]
		}
		if t := strings.TrimSpace(line); t != "" {
			lineCount++
			if collect {
				lines = append(lines, t)
			}
			if !tabular {
				if strings.IndexByte(t, '\t') >= 0 {
					tabs++
					if tabs >= 2 {
						tabular = true
					}
				}
				if !tabular && strings.Count(t, ",") >= 2 {
					commas++
					if commas >= 2 {
						tabular = true
					}
				}
				if !tabular && strings.Count(t, "|") >= 2 {
					pipes++
					if pipes >= 2 {
						tabular = true
					}
				}
				if !hasDollar && strings.IndexByte(t, '$') >= 0 {
					hasDollar = true
				}
				if hasDollar && lineCount >= 3 {
					tabular = true
				}
			}
		}
		if nl < 0 {
			break
		}
		scanned += nl + 1
		rem = rem[nl+1:]
		if !collect && lineCount >= 2 && (tabular || scanned >= codeHeadBytes) {
			break
		}
	}
	if lineCount < 2 {
		return lineCount, false, lines
	}
	return lineCount, tabular, lines
}

func isWordByte(c byte) bool {
	return (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9') || c == '_'
}

func matchWordAt(s string, i int, word string) bool {
	if i > 0 && isWordByte(s[i-1]) {
		return false
	}
	end := i + len(word)
	if end > len(s) || s[i:end] != word {
		return false
	}
	return end == len(s) || !isWordByte(s[end])
}

// looksCodeLike matches the same patterns as:
// (\bfunc\b|\bconst\b|\bimport\b|\breturn\b|\bSELECT\b|\bERROR\b|\bException\b|=>|\{\s*\n)
// in a single linear byte scan without regex backtracking/NFA overhead.
func looksCodeLike(s string) bool {
	n := len(s)
	for i := range n {
		switch s[i] {
		case 'f':
			if matchWordAt(s, i, "func") {
				return true
			}
		case 'c':
			if matchWordAt(s, i, "const") {
				return true
			}
		case 'i':
			if matchWordAt(s, i, "import") {
				return true
			}
		case 'r':
			if matchWordAt(s, i, "return") {
				return true
			}
		case 'S':
			if matchWordAt(s, i, "SELECT") {
				return true
			}
		case 'E':
			if matchWordAt(s, i, "ERROR") || matchWordAt(s, i, "Exception") {
				return true
			}
		case '=':
			if i+1 < n && s[i+1] == '>' {
				return true
			}
		case '{':
			j := i + 1
			for j < n {
				c := s[j]
				if c == '\n' {
					return true
				}
				if c == ' ' || c == '\t' || c == '\r' || c == '\f' {
					j++
					continue
				}
				break
			}
		}
	}
	return false
}

func sortDedupeLines(lines []string) string {
	uniq := slices.Clone(lines)
	slices.Sort(uniq)
	uniq = slices.Compact(uniq)
	return strings.Join(uniq, "\n")
}
