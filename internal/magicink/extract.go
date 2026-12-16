package magicink

import (
	"encoding/json"
	"regexp"
	"strings"
)

var (
	// lineTag matches a line that starts with markup.
	lineTag = regexp.MustCompile(`(?m)^[ \t]*<[a-zA-Z!]`)
	// widgetTag matches what sets a widget apart from a scrap of HTML.
	widgetTag = regexp.MustCompile(`(?i)<(script|style|svg)[\s>]`)
)

// ExtractWidget returns the widget in raw without what models like to put
// around it: an introduction, a Markdown code fence, an explanation. It returns
// raw, trimmed, when it finds no widget.
func ExtractWidget(raw string) string {
	raw = strings.TrimSpace(raw)
	var markup, data string // the longest of each
	for _, block := range fencedBlocks(raw) {
		switch {
		case strings.HasPrefix(block, "<"):
			if len(block) > len(markup) {
				markup = block
			}
		case len(block) > len(data) && json.Valid([]byte(block)):
			data = block
		}
	}
	if markup != "" { // JSON next to it is a sample
		return markup
	}
	if data != "" {
		return data
	}
	if json.Valid([]byte(raw)) {
		return raw
	}
	if loc := lineTag.FindStringIndex(raw); loc != nil {
		markup := raw[loc[0]:]
		if end := strings.LastIndexByte(markup, '>'); end >= 0 {
			markup = markup[:end+1]
		}
		return strings.TrimSpace(markup)
	}
	return StripCodeFence(raw)
}

// FindWidget returns the HTML or SVG widget written out in a reply that could
// as well be plain text, and whether there is one.
func FindWidget(reply string) (string, bool) {
	w := ExtractWidget(reply)
	return w, strings.HasPrefix(w, "<") && widgetTag.MatchString(w)
}

// fencedBlocks returns the contents of the Markdown code fences in s. A fence
// left open, as in a reply cut short, runs to the end.
func fencedBlocks(s string) []string {
	var blocks []string
	var cur []string
	open := false
	for line := range strings.Lines(s) {
		mark := strings.TrimSpace(line)
		switch {
		case !open && strings.HasPrefix(mark, "```"):
			open, cur = true, nil
		case open && mark == "```":
			open = false
			blocks = append(blocks, strings.TrimSpace(strings.Join(cur, "")))
		case open:
			cur = append(cur, line)
		}
	}
	if open {
		blocks = append(blocks, strings.TrimSpace(strings.Join(cur, "")))
	}
	return blocks
}
