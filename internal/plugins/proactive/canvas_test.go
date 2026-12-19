package proactive

import (
	"strings"
	"testing"

	"koto/internal/contract/proactive"

	"github.com/egoist/mygo/ui"
	"github.com/xleotranx/wada-kit/kernel/kerneltest"
	"github.com/xleotranx/wada-kit/kittest"
)

func TestCanvasInteractions(t *testing.T) {
	host := &kittest.Host{}
	var p *Plugin
	kerneltest.New(t, host.New, kerneltest.Keep(&p, func() *Plugin { return New(WithBridge(&fakeBridge{}), WithHeadless())().(*Plugin) }))
	if iconKoto() == nil {
		t.Fatal("missing canvas artwork")
	}
	p.showTab(tabRun)
	tt := ui.NewTester(func(c *ui.Context) {
		ui.Column(c).Fill().Children(func() {
			ui.Box(c).FillWidth().Height(40).Children(func() { p.stripView(c) })
			p.workbenchView(c)
		})
	}, 480, 420)
	tt.Frame()
	click := func(label string) {
		t.Helper()
		if err := tt.Click(label); err != nil {
			t.Fatal(err)
		}
		tt.Frame()
	}

	// Strip History icon -> Back to Actions
	click("History")
	if p.activeTab != tabHistory {
		t.Fatal("History did not open")
	}
	click("Back")
	if p.activeTab != tabRun {
		t.Fatal("Back did not return to Actions")
	}

	// Starter chip populates input on cold start
	click("Format messy JSON")
	if strings.TrimSpace(p.inputText) == "" {
		t.Fatal("starter chip did not populate inputText")
	}

	// Paste JSON -> primary picker row adapts to "Format JSON" -> Replace & Undo
	p.setSource(`{"app":"Koto","simple":true}`)
	tt.Frame()
	click("Format JSON")
	if !strings.Contains(p.outputText, "\n") {
		t.Fatalf("formatted JSON: %q", p.outputText)
	}
	original := p.inputText
	click("Replace")
	if p.inputText == original {
		t.Fatal("replace did not update source")
	}
	click("Undo")
	if p.inputText != original {
		t.Fatal("undo lost original")
	}

	// Picker list shows curated + 0ms quick actions directly
	click("Minify JSON")
	if strings.Contains(p.outputText, "\n") {
		t.Fatalf("expected minified JSON, got %q", p.outputText)
	}
}

func TestFormatCalendarRange(t *testing.T) {
	if got := formatCalendarRange("2026-12-19 15:00:00", "2026-12-19 15:45:00"); got != "Sat, Dec 19 · 3:00 – 3:45 PM" {
		t.Fatalf("same-period range = %q", got)
	}
	if got := formatCalendarRange("2026-12-19 11:30:00", "2026-12-19 13:00:00"); got != "Sat, Dec 19 · 11:30 AM – 1:00 PM" {
		t.Fatalf("cross-meridiem range = %q", got)
	}
	if got := formatCalendarRange("2026-12-18 15:00:00", "2026-12-19 16:00:00"); got != "Fri, Dec 18, 3:00 PM – Sat, Dec 19, 4:00 PM" {
		t.Fatalf("multi-day range = %q", got)
	}
	if got := formatCalendarRange("next week", ""); got != "next week" {
		t.Fatalf("invalid fallback = %q", got)
	}
}

func TestPickerActionsCapAndFilter(t *testing.T) {
	r := newRig(t)
	sel := proactive.SelectionContext{Text: `{"a":1}`, Writable: true}
	sugs := r.computeSuggestions(sel)

	items := r.pickerActions(sel, sugs, "")
	if len(items) != maxPickerItems {
		t.Fatalf("len(items) = %d, want %d", len(items), maxPickerItems)
	}
	if items[0].ID != "local-json-format" {
		t.Fatalf("items[0] = %q, want local-json-format", items[0].ID)
	}

	filtered := r.pickerActions(sel, sugs, "bullet points")
	if len(filtered) == 0 || filtered[0].ID != "custom-ask" {
		t.Fatalf("filtered[0] = %+v, want custom-ask", filtered)
	}
}

func TestGhostEditAutoDiffAndMissingKeyRecovery(t *testing.T) {
	t.Setenv("OPENCODE_API_KEY", "")
	r := newRig(t)
	srvURL := r.setBaseURL.Get()
	_ = r.setBaseURL.Set("https://api.example.com/v1")
	_ = r.saveSecretKey("")
	r.inputText = "rough draft sentence"

	act := r.action(t, "rewrite")
	r.runWorkbenchAction(act)
	r.h.Flush()
	if !r.outputNeedsKey {
		t.Fatal("expected outputNeedsKey=true on missing API key")
	}

	// Simulate inline Save & Retry against the server
	_ = r.setBaseURL.Set(srvURL)
	r.apiKeyDraft = "recovered-key"
	r.saveDraftAPIKey()
	if r.lastRunAction == nil {
		t.Fatal("expected lastRunAction to be retained")
	}
	r.runWorkbenchAction(*r.lastRunAction)
	r.h.Flush()
	if r.outputNeedsKey || r.outputErr != "" || r.outputText != "out1" {
		t.Fatalf("recovery failed: needsKey=%v err=%q out=%q", r.outputNeedsKey, r.outputErr, r.outputText)
	}
	if !r.showDiff {
		t.Fatal("expected Ghost Edit rewrite to enable showDiff automatically")
	}
}

func TestPreviewLine(t *testing.T) {
	if got := previewLine("  hello   \n\t world   foo  ", 11); got != "hello world…" {
		t.Fatalf("previewLine = %q, want %q", got, "hello world…")
	}
	if got := previewLine("  hello   world  ", 20); got != "hello world" {
		t.Fatalf("previewLine = %q, want %q", got, "hello world")
	}
	if got := previewLine("   \n\t  ", 10); got != "" {
		t.Fatalf("previewLine whitespace = %q, want empty", got)
	}
}

func BenchmarkPreviewLine2MB(b *testing.B) {
	text := strings.Repeat("plain prose words here. ", 90000)
	for b.Loop() {
		previewLine(text, 52)
	}
}
