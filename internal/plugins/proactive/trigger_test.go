package proactive

import (
	"runtime"
	"slices"
	"testing"

	"koto/internal/contract/proactive"
	"koto/internal/platform"

	"github.com/egoist/mygo/ui"
)

func TestTriggerSelectionAndReplaceFlow(t *testing.T) {
	r := newRig(t)
	r.bridge.replaceOK = true

	// 1. Ignored app skips trigger and releases AX target
	r.ignoreApp("com.apple.Terminal", "Terminal")
	r.onMouseSelection(platform.Point{X: 200, Y: 300}, false, proactive.SelectionContext{
		Text:     "echo hello world",
		AppName:  "Terminal",
		BundleID: "com.apple.Terminal",
		Writable: true,
		TargetID: 41,
		Source:   "selection",
	})
	if r.selection.Text != "" {
		t.Fatalf("expected ignored app to be skipped, got selection %+v", r.selection)
	}
	if len(r.bridge.releasedTargets) != 1 || r.bridge.releasedTargets[0] != 41 {
		t.Fatalf("releasedTargets = %v, want [41]", r.bridge.releasedTargets)
	}

	// 2. Allowed app sets pillPrimary and stores selection
	r.onMouseSelection(platform.Point{X: 220, Y: 320}, false, proactive.SelectionContext{
		Text:     "please fix this rough sentence",
		AppName:  "Notes",
		BundleID: "com.apple.Notes",
		Writable: true,
		TargetID: 77,
		Source:   "selection",
	})
	if r.selection.TargetID != 77 || r.pillPrimary.ID != "rewrite" {
		t.Fatalf("selection=%+v pillPrimary=%+v", r.selection, r.pillPrimary)
	}

	// 3. Clicking primary pill button runs into preview card without dropping TargetID
	r.runPillPrimary()
	r.h.Flush()
	if r.outputText != "out1" {
		t.Fatalf("outputText = %q, want out1", r.outputText)
	}
	if !r.hasExternalReplaceTarget() {
		t.Fatal("expected external replace target to remain valid for preview card")
	}

	// 4. Replace applies via bridge.ReplaceText and hides panel
	r.replaceExternalSelection()
	r.h.Flush()
	if r.bridge.replacedTarget != 77 || r.bridge.replacedText != "out1" {
		t.Fatalf("ReplaceText got target=%d text=%q", r.bridge.replacedTarget, r.bridge.replacedText)
	}
	if !r.host.Hidden {
		t.Fatal("expected panel to hide after successful Replace")
	}
}

func TestReplaceSurvivesPopupBlur(t *testing.T) {
	if runtime.GOOS != "windows" {
		t.Skip("Windows restores editor focus during asynchronous Replace")
	}
	for _, success := range []bool{true, false} {
		r := newRig(t)
		r.bridge.replaceOK = success
		r.openPanelForSelection(proactive.SelectionContext{
			Text: "draft", Writable: true, TargetID: 81, Source: "selection",
		}, platform.Point{})
		r.outputText = "revision"
		r.replaceExternalSelection()
		// SetForegroundWindow blurs the real popup before UIA validates the range.
		r.onPanelHide()
		if slices.Contains(r.bridge.releasedTargets, 81) {
			t.Fatal("popup blur invalidated the in-flight paste")
		}
		r.h.Flush()
		if r.selection.TargetID != 0 || !slices.Equal(r.bridge.releasedTargets, []uint64{81}) {
			t.Fatalf("target cleanup after blur: %v", r.bridge.releasedTargets)
		}
		if (r.host.Copied == "revision") == success {
			t.Fatalf("replace success=%v, copied=%q", success, r.host.Copied)
		}
	}
}

func TestReplaceBlurDoesNotReleaseNewSelection(t *testing.T) {
	if runtime.GOOS != "windows" {
		t.Skip("Windows replaces selections asynchronously")
	}
	r := newRig(t)
	r.openPanelForSelection(proactive.SelectionContext{
		Text: "draft", Writable: true, TargetID: 81, Source: "selection",
	}, platform.Point{})
	r.outputText = "revision"
	r.replaceExternalSelection()
	r.onPanelHide()
	r.onMouseSelection(platform.Point{}, false, proactive.SelectionContext{
		Text: "another draft", Writable: true, TargetID: 82, Source: "selection",
	})
	r.h.Flush()
	if r.selection.TargetID != 82 || slices.Contains(r.bridge.releasedTargets, 82) || r.host.Copied != "" {
		t.Fatal("late Replace completion affected a newer selection")
	}
}

func TestDismissTriggerOwnership(t *testing.T) {
	r := newRig(t)

	// When pill owns the selection, dismissTrigger releases it
	r.onMouseSelection(platform.Point{X: 100, Y: 100}, false, proactive.SelectionContext{
		Text:     "hello world",
		AppName:  "Notes",
		BundleID: "com.apple.Notes",
		Writable: true,
		TargetID: 88,
		Source:   "selection",
	})
	if r.panelOwnsSelection {
		t.Fatal("expected panelOwnsSelection to be false while pill is open")
	}
	r.dismissTrigger()
	if r.selection.Text != "" || len(r.bridge.releasedTargets) != 1 || r.bridge.releasedTargets[0] != 88 {
		t.Fatalf("dismissTrigger did not release pill target: sel=%+v released=%v", r.selection, r.bridge.releasedTargets)
	}

	// When panel owns the selection (e.g. preview card open), dismissTrigger preserves it
	r.onMouseSelection(platform.Point{X: 100, Y: 100}, false, proactive.SelectionContext{
		Text:     "hello world",
		AppName:  "Notes",
		BundleID: "com.apple.Notes",
		Writable: true,
		TargetID: 99,
		Source:   "selection",
	})
	r.runPillPrimary()
	if !r.panelOwnsSelection {
		t.Fatal("expected panelOwnsSelection to be true after opening preview card")
	}
	r.dismissTrigger()
	if r.selection.TargetID != 99 {
		t.Fatalf("dismissTrigger cleared panel-owned target: sel=%+v", r.selection)
	}
}

func TestIgnoreAppSyncsBridgeAndOnPanelHideOwnership(t *testing.T) {
	r := newRig(t)

	r.ignoreApp("com.apple.Terminal", "Terminal")
	if !slices.Equal(r.bridge.ignoredBundles, []string{"com.apple.Terminal"}) {
		t.Fatalf("ignoredBundles = %v, want [com.apple.Terminal]", r.bridge.ignoredBundles)
	}
	r.unignoreApp("com.apple.Terminal")
	if len(r.bridge.ignoredBundles) != 0 {
		t.Fatalf("expected empty ignoredBundles after unignore, got %v", r.bridge.ignoredBundles)
	}

	// onPanelHide must preserve a pill-owned selection (panelOwnsSelection == false)
	r.onMouseSelection(platform.Point{X: 100, Y: 100}, false, proactive.SelectionContext{
		Text:     "hello world",
		AppName:  "Notes",
		BundleID: "com.apple.Notes",
		Writable: true,
		TargetID: 51,
		Source:   "selection",
	})
	r.onPanelHide()
	if r.selection.TargetID != 51 {
		t.Fatalf("onPanelHide cleared pill-owned selection: %+v", r.selection)
	}

	// onPanelHide must release a panel-owned selection (panelOwnsSelection == true)
	r.runPillPrimary()
	r.onPanelHide()
	if r.selection.TargetID != 0 || !slices.Contains(r.bridge.releasedTargets, 51) {
		t.Fatalf("onPanelHide did not release panel-owned selection: sel=%+v released=%v", r.selection, r.bridge.releasedTargets)
	}
}

func TestTriggerFromShortcutAndReplaceFallback(t *testing.T) {
	r := newRig(t)

	// Empty capture opens workbench tabRun
	r.triggerFromShortcut()
	r.h.Flush()
	if r.activeTab != tabRun || r.host.Hidden {
		t.Fatalf("empty shortcut: activeTab=%v hidden=%v", r.activeTab, r.host.Hidden)
	}

	// Non-empty capture shows pill and supports replace failure fallback copy
	r.bridge.captureSel = platform.CapturedSelection{
		Text:     "make this cleaner",
		AppName:  "Notes",
		BundleID: "com.apple.Notes",
		Writable: true,
		TargetID: 61,
	}
	r.triggerFromShortcut()
	r.h.Flush()
	if r.selection.TargetID != 61 || r.pillPrimary.ID != "rewrite" {
		t.Fatalf("shortcut selection=%+v pillPrimary=%+v", r.selection, r.pillPrimary)
	}

	r.runPillPrimary()
	r.h.Flush()
	r.bridge.replaceOK = false
	r.replaceExternalSelection()
	r.h.Flush()
	if r.host.Copied != "out1" {
		t.Fatalf("fallback Copied = %q, want out1", r.host.Copied)
	}
	if !slices.Contains(r.host.Toasts, "Couldn't replace in Notes") {
		t.Fatalf("expected fallback toast, got %v", r.host.Toasts)
	}
}

func TestDropdownViewWithManyPinnedActions(t *testing.T) {
	r := newRig(t)
	for i := range r.actions {
		r.actions[i].Pinned = true
	}
	r.onMouseSelection(platform.Point{X: 120, Y: 120}, false, proactive.SelectionContext{
		Text:     "hello world",
		AppName:  "Notes",
		BundleID: "com.apple.Notes",
		Source:   "selection",
	})
	tt := ui.NewTester(r.dropdownView, dropWidth, dropMaxHeight)
	tt.Frame()
}
