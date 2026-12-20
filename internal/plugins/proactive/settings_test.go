package proactive

import (
	"slices"
	"testing"

	"koto/internal/contract/proactive"

	"github.com/egoist/mygo/ui"
)

func TestMoveActionPersistsOrder(t *testing.T) {
	r := newRig(t)
	if len(r.actions) < 2 {
		t.Fatalf("expected seeded actions, got %d", len(r.actions))
	}
	first, second := r.actions[0].ID, r.actions[1].ID
	r.moveAction(0, 1)
	if r.actions[0].ID != second || r.actions[1].ID != first {
		t.Fatalf("order = [%s, %s], want [%s, %s]", r.actions[0].ID, r.actions[1].ID, second, first)
	}
	reloaded, err := r.db.ListActions()
	if err != nil {
		t.Fatal(err)
	}
	if reloaded[0].ID != second || reloaded[1].ID != first {
		t.Fatalf("persisted order = [%s, %s], want [%s, %s]", reloaded[0].ID, reloaded[1].ID, second, first)
	}
}

func TestCloseActionEditorCancelsLiveTest(t *testing.T) {
	r := newRig(t)
	r.answer.Store("stale test result")

	r.editing = true
	r.editDraft = r.actions[0]
	r.runActionLiveTest()
	if !r.liveTestRun {
		t.Fatal("expected liveTestRun to be true")
	}

	r.closeActionEditor()
	r.h.Flush()
	if r.editing || r.liveTestRun || r.liveTestOut != "" || r.liveTestErr != "" {
		t.Fatalf("expected editor closed and live test cancelled/reset, editing=%v liveTestRun=%v out=%q err=%q",
			r.editing, r.liveTestRun, r.liveTestOut, r.liveTestErr)
	}
}

func TestActionPickerOptionsDisambiguatesDuplicates(t *testing.T) {
	actions := []proactive.Action{
		{ID: "a1", Name: "Summarize"},
		{ID: "a2", Name: "Summarize"},
		{ID: "a3", Name: "Translate"},
	}
	labels, ids, cur := actionPickerOptions(actions, "a2")
	if !slices.Equal(labels, []string{"Summarize", "Summarize (2)", "Translate"}) {
		t.Fatalf("labels = %v", labels)
	}
	if !slices.Equal(ids, []string{"a1", "a2", "a3"}) {
		t.Fatalf("ids = %v", ids)
	}
	if cur != "Summarize (2)" {
		t.Fatalf("cur = %q, want Summarize (2)", cur)
	}
}

func TestGeneralSettingsShowsAISuggestionSwitch(t *testing.T) {
	r := newRig(t)
	tt := ui.NewTester(r.settingsGeneralView, 680, 600)
	tt.Frame()
	if !tt.HasText("AI Smart Suggestion on select") {
		t.Fatal("General settings does not show the AI Smart Suggestion switch")
	}
}

func TestPermissionChecksAreCachedUntilInvalidated(t *testing.T) {
	r := newRig(t)
	_ = r.accessibilityTrusted()
	_ = r.screenCaptureTrusted()
	_ = r.accessibilityTrusted()
	_ = r.screenCaptureTrusted()
	if r.bridge.axChecks != 1 || r.bridge.ocrChecks != 1 {
		t.Fatalf("expected cached checks (1,1), got (%d,%d)", r.bridge.axChecks, r.bridge.ocrChecks)
	}
	r.invalidatePermissions()
	_ = r.accessibilityTrusted()
	if r.bridge.axChecks != 2 || r.bridge.ocrChecks != 2 {
		t.Fatalf("expected refreshed checks (2,2), got (%d,%d)", r.bridge.axChecks, r.bridge.ocrChecks)
	}
}
