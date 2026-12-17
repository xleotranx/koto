package proactive

import (
	"strings"
	"testing"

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
	}, 560, 340)
	tt.Frame()
	click := func(label string) {
		t.Helper()
		if err := tt.Click(label); err != nil {
			t.Fatal(err)
		}
		tt.Frame()
	}

	// Strip menu -> History -> Back to Actions
	click("Koto menu")
	if err := tt.ChooseMenuItem("History"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if p.activeTab != tabHistory {
		t.Fatal("History did not open")
	}
	click("‹  Back to Actions")

	// Paste JSON -> primary split button adapts to "Format JSON" -> Replace & Undo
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

	// Dropdown menu shows curated quick actions
	click("More actions")
	if err := tt.ChooseMenuItem("Minify JSON"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if strings.Contains(p.outputText, "\n") {
		t.Fatalf("expected minified JSON, got %q", p.outputText)
	}
}
