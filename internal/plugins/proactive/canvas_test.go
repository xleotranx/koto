package proactive

import (
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"
	"github.com/xleotranx/wada-kit/kernel"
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

func TestOptionTUsesPanelAndPreservesDraft(t *testing.T) {
	r := newRig(t)
	r.inputText = "unfinished draft"
	r.instruction = "make it shorter"
	r.mode = ink
	r.expanded = true
	r.host.Hidden = true
	for _, entry := range kernel.Items(r.ctx, kernel.Commands) {
		if entry.ID == "proactive.spotlight.global" && entry.Value.Global == "alt+t" {
			entry.Value.Run()
		}
	}
	if r.spotStage != spotInput || r.host.Hidden || !r.bridge.overlayShown {
		t.Fatal("Option T did not show the selection panel")
	}
	tt := ui.NewTester(func(c *ui.Context) {
		ui.Column(c).Fill().Children(func() {
			ui.Box(c).FillWidth().Height(40).Children(func() { r.stripView(c) })
			r.workbenchView(c)
		})
	}, 600, 660)
	tt.Frame()
	click := func(label string) {
		t.Helper()
		if err := tt.Click(label); err != nil {
			t.Fatal(err)
		}
		r.h.Flush()
		tt.Frame()
	}
	for _, label := range []string{"Ghost Edit", "Living Actions", "Magic Ink", "Selected text · Slack", "Improve"} {
		if _, ok := tt.Find(label); !ok {
			t.Fatalf("missing %s", label)
		}
	}
	click("Pin")
	r.dismissUnpinnedOverlays()
	if r.host.Hidden || r.bridge.overlayShown {
		t.Fatal("pinned panel dismissed")
	}
	click("Pinned")
	click("Living Actions")
	click("Magic Ink")
	click("Ghost Edit")
	click("Improve")
	if r.spotOutput != "out1" || r.inputText != "unfinished draft" {
		t.Fatal("wrong session received the result")
	}
	click("Show Diff")
	if !r.spotShowDiff || r.showDiff {
		t.Fatal("wrong diff")
	}
	click("Replace")
	if r.bridge.applied != "out1" {
		t.Fatal("selection was not replaced")
	}
	click("Undo Replace")
	if r.bridge.applied != "" {
		t.Fatal("undo failed")
	}
	click("Edit source")
	tt.Type("grammar")
	tt.Frame()
	if r.spotQuery != "grammar" || !tt.HasText("Fix Grammar") {
		t.Fatalf("action search unavailable: %q", r.spotQuery)
	}
	tt.Key(0, ui.KeyDown)
	tt.Key(0, ui.KeyEnter)
	r.h.Flush()
	tt.Frame()
	if r.spotActionID != "fix-grammar" {
		t.Fatalf("search chose %q", r.spotActionID)
	}
	click("Hide Koto")
	if r.spotStage != spotOff || !r.host.Hidden || r.bridge.overlayShown || r.spotSel.TargetID != 0 {
		t.Fatal("session still active")
	}
	if r.mode != ink || !r.expanded || r.inputText != "unfinished draft" || r.instruction != "make it shorter" {
		t.Fatal("lost previous draft")
	}
}
