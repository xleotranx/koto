package magicink

import (
	"strings"
	"testing"
)

func TestExtractWidget(t *testing.T) {
	const widget = "<style>.a{color:red}</style>\n<div class=\"a\">Hi</div>\n<script>\nif (1 > 0) {}\n</script>"
	for name, tc := range map[string]struct {
		raw, want string
		found     bool
	}{
		"bare":         {widget, widget, true},
		"fenced":       {"```html\n" + widget + "\n```", widget, true},
		"explained":    {"Here's a widget.\n```html\n" + widget + "\n```\n### How it works\nEdit `slots`:\n```js\nslots = []\n```", widget, true},
		"not fenced":   {"Here's a widget.\n\n" + widget + "\n\nTap a slot to vote.", widget, true},
		"cut short":    {"Sure:\n```html\n" + widget, widget, true},
		"cut in a tag": {"a > b\n<svg width", "<svg width", true},
		"json":         {"Here:\n```json\n{\"items\":[]}\n```\nDone.", `{"items":[]}`, false},
		"sample data":  {"```html\n" + widget + "\n```\nData:\n```json\n{\"slots\":[\"" + strings.Repeat("a", 200) + "\"]}\n```", widget, true},
		"prose":        {"Use a <style> tag, as in a > b.", "Use a <style> tag, as in a > b.", false},
		"other code":   {"Run:\n```go\nfmt.Println(\"<script>\")\n```", "Run:\n```go\nfmt.Println(\"<script>\")\n```", false},
	} {
		if got := ExtractWidget(tc.raw); got != tc.want {
			t.Errorf("%s: ExtractWidget = %q, want %q", name, got, tc.want)
		}
		if _, found := FindWidget(tc.raw); found != tc.found {
			t.Errorf("%s: FindWidget found = %v, want %v", name, found, tc.found)
		}
	}
}
