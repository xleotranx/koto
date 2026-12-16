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
	"sort"
	"strings"
	"time"
	"unicode"

	"koto/internal/contract/proactive"
)

var (
	reFileLine = regexp.MustCompile(`^([~./A-Za-z0-9_\- ]+\.[A-Za-z0-9]{1,8})(?::(\d+))?(?::\d+)?$`)
	reDateTime = regexp.MustCompile(`(?i)\b(today|tomorrow|monday|tuesday|wednesday|thursday|friday|saturday|sunday|next week|\d{4}-\d{2}-\d{2}|\d{1,2}(:\d{2})?\s?(am|pm))\b`)
	reCodeLike = regexp.MustCompile(`(\bfunc\b|\bconst\b|\bimport\b|\breturn\b|\bSELECT\b|\bERROR\b|\bException\b|=>|\{\s*\n)`)
)

var trackingParams = map[string]bool{
	"utm_source": true, "utm_medium": true, "utm_campaign": true,
	"utm_term": true, "utm_content": true, "utm_id": true,
	"fbclid": true, "gclid": true, "dclid": true, "msclkid": true,
	"mc_cid": true, "mc_eid": true, "igshid": true, "si": true,
	"ref": true, "ref_src": true, "spm": true, "_hsenc": true, "_hsmi": true,
}

// Suggest inspects sel in <1ms and returns ranked proactive suggestions.
func Suggest(sel proactive.SelectionContext) []proactive.Suggestion {
	text := strings.TrimSpace(sel.Text)
	if text == "" {
		return nil
	}

	var out []proactive.Suggestion

	// 1. JSON Format / Minify (0ms deterministic)
	if pretty, mini, ok := tryJSON(text); ok {
		out = append(out,
			proactive.Suggestion{
				ActionID:     "local-json-format",
				Title:        "Format JSON",
				Subtitle:     "Pretty-print with 2-space indent · 0ms",
				Badge:        "Instant",
				Kind:         proactive.ActionLocal,
				Score:        98,
				Replaceable:  true,
				LocalPreview: pretty,
				RunLocal: func(context.Context, proactive.SelectionContext) (string, error) {
					return pretty, nil
				},
			},
			proactive.Suggestion{
				ActionID:     "local-json-minify",
				Title:        "Minify JSON",
				Subtitle:     "Compact single-line JSON · 0ms",
				Badge:        "Instant",
				Kind:         proactive.ActionLocal,
				Score:        76,
				Replaceable:  true,
				LocalPreview: mini,
				RunLocal: func(context.Context, proactive.SelectionContext) (string, error) {
					return mini, nil
				},
			},
		)
	}

	// 2. Clean Tracking URL (0ms deterministic)
	if cleaned, subtitle, ok := tryCleanURL(text); ok {
		out = append(out, proactive.Suggestion{
			ActionID:     "local-clean-url",
			Title:        "Clean Tracking URL",
			Subtitle:     subtitle,
			Badge:        "Instant",
			Kind:         proactive.ActionLocal,
			Score:        97,
			Replaceable:  true,
			LocalPreview: cleaned,
			RunLocal: func(context.Context, proactive.SelectionContext) (string, error) {
				return cleaned, nil
			},
		})
	}

	// 3. JWT / Base64 Decode (0ms deterministic)
	if decoded, label, subtitle, ok := tryDecodeToken(text); ok {
		out = append(out, proactive.Suggestion{
			ActionID:     "local-decode-token",
			Title:        label,
			Subtitle:     subtitle,
			Badge:        "Instant",
			Kind:         proactive.ActionLocal,
			Score:        95,
			Replaceable:  false,
			LocalPreview: decoded,
			RunLocal: func(context.Context, proactive.SelectionContext) (string, error) {
				return decoded, nil
			},
		})
	}

	// 4. File:line Living OS Action + Agent Read File
	if path, line, ok := FilePath(text); ok {
		out = append(out,
			proactive.Suggestion{
				ActionID:    "os-open-path",
				Title:       "Open File Path",
				Subtitle:    text,
				Badge:       "Living Action",
				Kind:        proactive.ActionOS,
				Score:       92,
				FilePath:    path,
				FileLine:    line,
				Replaceable: false,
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

	// 4b. Web URL -> Fetch & Act with PiG Agent
	if !strings.ContainsAny(text, " \n\r\t") && (strings.HasPrefix(text, "http://") || strings.HasPrefix(text, "https://")) {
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
	if reDateTime.MatchString(text) && len(text) <= 420 {
		out = append(out, proactive.Suggestion{
			ActionID: "calendar-event",
			Title:    "Add to Calendar",
			Subtitle: "Extract date, time & title for 1-click Calendar event",
			Badge:    "Living Action",
			Kind:     proactive.ActionOS,
			Score:    90,
		})
	}

	// 6. Numbers / Delimited data -> Magic Ink Sortable Table
	lines := nonEmptyLines(text)
	if looksTabular(text, lines) {
		out = append(out, proactive.Suggestion{
			ActionID: "magic-table",
			Title:    "Interactive Table",
			Subtitle: "Sortable Magic Ink table & CSV export",
			Badge:    "Magic Ink",
			Kind:     proactive.ActionMagicInk,
			Score:    87,
		})
	}

	// 7. Multi-line list / tasks -> Magic Ink Interactive Checklist
	if len(lines) >= 2 {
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
	if reCodeLike.MatchString(text) {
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
	if len(lines) >= 3 && len(text) <= 10000 {
		sorted := sortDedupeLines(lines)
		if sorted != text {
			out = append(out, proactive.Suggestion{
				ActionID:     "local-sort-lines",
				Title:        "Sort & Dedupe Lines",
				Subtitle:     "Alphabetical unique lines · 0ms",
				Badge:        "Instant",
				Kind:         proactive.ActionLocal,
				Score:        62,
				Replaceable:  true,
				LocalPreview: sorted,
				RunLocal: func(context.Context, proactive.SelectionContext) (string, error) {
					return sorted, nil
				},
			})
		}
	}

	// 10. Context App & Writable Boosts
	if sel.Writable {
		out = append(out, proactive.Suggestion{
			ActionID:    "rewrite",
			Title:       "Ghost Rewrite",
			Subtitle:    "Improve clarity & flow with word-level diff",
			Badge:       "Ghost Edit",
			Kind:        proactive.ActionAI,
			Score:       85,
			Replaceable: true,
		})
	}
	if isMessagingApp(sel.AppName, sel.BundleID) && !sel.Writable {
		out = append(out, proactive.Suggestion{
			ActionID: "reply-draft",
			Title:    "Draft Reply",
			Subtitle: "Write a ready-to-send response for " + sel.AppName,
			Badge:    sel.AppName,
			Kind:     proactive.ActionAI,
			Score:    86,
		})
	}

	sort.SliceStable(out, func(i, j int) bool {
		return out[i].Score > out[j].Score
	})
	return out
}

func tryJSON(s string) (pretty string, minified string, ok bool) {
	isObj := strings.HasPrefix(s, "{") && strings.HasSuffix(s, "}")
	isArr := strings.HasPrefix(s, "[") && strings.HasSuffix(s, "]")
	if !isObj && !isArr {
		return "", "", false
	}
	var v any
	if err := json.Unmarshal([]byte(s), &v); err != nil {
		return "", "", false
	}
	var pBuf, mBuf bytes.Buffer
	enc := json.NewEncoder(&pBuf)
	enc.SetEscapeHTML(false)
	enc.SetIndent("", "  ")
	if err := enc.Encode(v); err != nil {
		return "", "", false
	}
	mEnc := json.NewEncoder(&mBuf)
	mEnc.SetEscapeHTML(false)
	if err := mEnc.Encode(v); err != nil {
		return "", "", false
	}
	return strings.TrimSpace(pBuf.String()), strings.TrimSpace(mBuf.String()), true
}

func tryCleanURL(s string) (cleaned, subtitle string, ok bool) {
	if strings.ContainsAny(s, " \n\r\t") || (!strings.HasPrefix(s, "http://") && !strings.HasPrefix(s, "https://")) {
		return "", "", false
	}
	u, err := url.Parse(s)
	if err != nil || u.Host == "" {
		return "", "", false
	}
	q := u.Query()
	removed := 0
	for k := range q {
		if trackingParams[strings.ToLower(k)] || strings.HasPrefix(strings.ToLower(k), "utm_") {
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

func tryDecodeToken(s string) (decoded, label, subtitle string, ok bool) {
	if strings.ContainsAny(s, " \n\r\t") || len(s) < 12 {
		return "", "", "", false
	}
	parts := strings.Split(s, ".")
	if len(parts) == 3 && len(parts[0]) >= 8 && len(parts[1]) >= 8 {
		hdr, err1 := base64.RawURLEncoding.DecodeString(parts[0])
		pld, err2 := base64.RawURLEncoding.DecodeString(parts[1])
		if err1 == nil && err2 == nil {
			var hObj map[string]any
			var pObj map[string]any
			if json.Unmarshal(hdr, &hObj) == nil && json.Unmarshal(pld, &pObj) == nil {
				hPretty, _ := json.MarshalIndent(hObj, "", "  ")
				pPretty, _ := json.MarshalIndent(pObj, "", "  ")
				sub := "Decoded locally · 0ms"
				if expRaw, ok := pObj["exp"].(float64); ok && expRaw > 0 {
					expTime := time.Unix(int64(expRaw), 0)
					if time.Now().After(expTime) {
						sub = "Expired " + expTime.Format("2006-01-02 15:04") + " · 0ms"
					} else {
						sub = "Valid until " + expTime.Format("2006-01-02 15:04") + " · 0ms"
					}
				}
				return "Header:\n" + string(hPretty) + "\n\nPayload:\n" + string(pPretty), "Decode JWT", sub, true
			}
		}
	}
	if len(s)%4 == 0 && !strings.Contains(s, "://") {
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
	if strings.ContainsAny(s, "\n\r") || len(s) > 260 {
		return "", 0, false
	}
	m := reFileLine.FindStringSubmatch(s)
	if len(m) == 0 {
		return "", 0, false
	}
	path := m[1]
	if !strings.Contains(path, "/") {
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

func nonEmptyLines(s string) []string {
	raw := strings.Split(strings.ReplaceAll(s, "\r\n", "\n"), "\n")
	var out []string
	for _, line := range raw {
		if t := strings.TrimSpace(line); t != "" {
			out = append(out, t)
		}
	}
	return out
}

func looksTabular(s string, lines []string) bool {
	if len(lines) < 2 {
		return false
	}
	tabs := 0
	commas := 0
	pipes := 0
	for _, l := range lines {
		if strings.Contains(l, "\t") {
			tabs++
		}
		if strings.Count(l, ",") >= 2 {
			commas++
		}
		if strings.Count(l, "|") >= 2 {
			pipes++
		}
	}
	return tabs >= 2 || commas >= 2 || pipes >= 2 || (strings.Contains(s, "$") && len(lines) >= 3)
}

func sortDedupeLines(lines []string) string {
	seen := make(map[string]bool, len(lines))
	var uniq []string
	for _, l := range lines {
		if !seen[l] {
			seen[l] = true
			uniq = append(uniq, l)
		}
	}
	sort.Strings(uniq)
	return strings.Join(uniq, "\n")
}

func isMessagingApp(appName, bundleID string) bool {
	low := strings.ToLower(appName + " " + bundleID)
	for _, k := range []string{"slack", "mail", "messages", "discord", "telegram", "teams", "outlook"} {
		if strings.Contains(low, k) {
			return true
		}
	}
	return false
}
