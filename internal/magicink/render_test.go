package magicink

import (
	"strings"
	"testing"
)

func TestRenderWidgetsAndCSP(t *testing.T) {
	doc := RenderWidget("magic-checklist", "```json\n{\"items\":[{\"text\":\"Ship Koto\",\"checked\":false}]}\n```", true)
	if !strings.Contains(doc, "default-src 'none'") {
		t.Fatal("missing strict CSP meta tag")
	}
	if !strings.Contains(doc, "Ship Koto") || !strings.Contains(doc, "#211f1c") {
		t.Fatalf("expected dark checklist document, got:\n%s", doc)
	}

	tbl := RenderWidget("magic-table", `{"columns":["Item","Cost"],"rows":[["API","$5"]]}`, false)
	if !strings.Contains(tbl, "Interactive Table") || !strings.Contains(tbl, "#fcfbf9") {
		t.Fatalf("expected light table document, got:\n%s", tbl)
	}
}
