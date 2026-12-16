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
	}, 600, 340)
	tt.Frame()
	click := func(label string) {
		t.Helper()
		if err := tt.Click(label); err != nil {
			t.Fatal(err)
		}
		tt.Frame()
	}
	click("Koto menu")
	if err := tt.ChooseMenuItem("History"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if p.activeTab != tabHistory {
		t.Fatal("History did not open")
	}
	click("‹  Back to Actions")
	click("Living Actions")
	click("JSON")
	if !strings.Contains(p.outputText, "\n") {
		t.Fatalf("formatted example: %q", p.outputText)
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
	click("Magic Ink")
	click("Checklist")
	if !strings.Contains(p.wbWebViewHTML, "Interactive Checklist") {
		t.Fatal("missing checklist")
	}
	click("Edit source")
	click("Table")
	if !strings.Contains(p.wbWebViewHTML, "Interactive Table") {
		t.Fatal("missing table")
	}
	click("Ghost Edit")
	click("More")
	if _, ok := tt.Find("Run Agent"); !ok {
		t.Fatal("missing agent")
	}
}
