package proactive

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"koto/internal/contract/proactive"
	"koto/internal/platform"

	"github.com/xleotranx/wada-kit/kernel"
	"github.com/xleotranx/wada-kit/kernel/kerneltest"
	"github.com/xleotranx/wada-kit/kittest"
	kitsettings "github.com/xleotranx/wada-kit/plugins/settings"
)

// fieldBridge keeps the native rules of Replace and Undo: one Replace at a
// time, and Undo only of the text that Replace wrote.
type fieldBridge struct {
	*fakeBridge
	applied string
	sources []string // what each Replace and Undo named as the original
	openErr error
}

func (f *fieldBridge) ReplaceText(_ uint64, source, result string, undo bool) bool {
	f.sources = append(f.sources, source)
	if undo != (f.applied != "") || undo && result != f.applied {
		return false
	}
	f.applied = result
	if undo {
		f.applied = ""
	}
	return true
}

func (f *fieldBridge) OpenPath(path string, line int) error {
	_ = f.fakeBridge.OpenPath(path, line)
	return f.openErr
}

type rig struct {
	*Plugin
	h        *kerneltest.Harness
	host     *kittest.Host
	bridge   *fieldBridge
	lastBody atomic.Value
	answer   atomic.Value // replaces out1, out2 and so on
}

// newRig starts the plugin with a provider that answers out1, out2 and so on.
func newRig(t *testing.T) *rig {
	t.Helper()
	r := &rig{host: &kittest.Host{}, bridge: &fieldBridge{fakeBridge: &fakeBridge{
		sel: platform.CapturedSelection{Text: "original", AppName: "Slack", Writable: true, TargetID: 7},
	}}}
	var n atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		body, _ := io.ReadAll(req.Body)
		r.lastBody.Store(string(body))
		w.Header().Set("Content-Type", "text/event-stream")
		answer, ok := r.answer.Load().(string)
		if !ok {
			answer = fmt.Sprintf("out%d", n.Add(1))
		}
		content, _ := json.Marshal(answer)
		_, _ = fmt.Fprintf(w, "data: {\"choices\":[{\"delta\":{\"content\":%s},\"finish_reason\":\"stop\"}]}\n\ndata: [DONE]\n\n", content)
	}))
	t.Cleanup(srv.Close)
	r.h = kerneltest.New(t, r.host.New, kerneltest.Keep(&r.Plugin, func() *Plugin {
		return New(WithBridge(r.bridge), WithHeadless())().(*Plugin)
	}), kitsettings.New)
	_ = r.setBaseURL.Set(srv.URL)
	_ = r.saveSecretKey("k")
	return r
}

func (r *rig) action(t *testing.T, id string) proactive.Action {
	t.Helper()
	a, ok := r.findAction(id)
	if !ok {
		t.Fatalf("missing preset %s", id)
	}
	return a
}

func TestMagicInkUsesItsOwnPrompt(t *testing.T) {
	r := newRig(t)
	r.inputText = "text"
	a := r.action(t, "magic-checklist")
	a.Prompt += " Answer in {{app}} style."
	r.runWorkbenchAction(a)
	r.h.Flush()
	if body := r.lastBody.Load().(string); !strings.Contains(body, "Answer in Koto style.") || strings.Count(body, "Extract every actionable") != 1 {
		t.Errorf("edited recipe sent %s", body)
	}
	r.runProposedAction(proactive.ProposedAction{Title: "Budget", Kind: proactive.ActionMagicInk, Prompt: "Make a budget calculator"})
	r.h.Flush()
	if body := r.lastBody.Load().(string); !strings.Contains(body, "Make a budget calculator") || !strings.Contains(body, "ONLY an HTML fragment") {
		t.Errorf("proposed action sent %s", body)
	}
}

func TestChangingTheHotkeyRebindsIt(t *testing.T) {
	r := newRig(t)
	_ = r.setHotkey.Set("cmd-shift-t")
	r.registerHotkey()
	var got []string
	for _, e := range kernel.Items(r.ctx, kernel.Commands) {
		if e.ID == "proactive.spotlight.global" {
			got = append(got, e.Value.Global)
		}
	}
	if !slices.Equal(got, []string{"cmd+shift+t"}) {
		t.Fatalf("global shortcuts = %q", got)
	}
	if hint := r.hotkeyHint(); hint != "⌘⇧T" {
		t.Fatalf("hint = %q", hint)
	}
}

func TestCalendarSaveStaysWithItsRun(t *testing.T) {
	r := newRig(t)
	draft := func(title string) {
		r.resetWorkbenchOutcome()
		r.resetSpotlightResult()
		r.hasCalendar, r.calendarDraft = true, proactive.CalendarDraft{Title: title}
		r.spotHasCal, r.spotCalDraft = true, proactive.CalendarDraft{Title: title}
	}
	draft("A")
	r.confirmWorkbenchCalendar()
	r.confirmSpotlightCalendar()
	draft("B")
	r.h.Flush()
	if r.calendarSaved || r.spotCalSaved {
		t.Fatalf("B shows A's event as its own: canvas=%v spotlight=%v", r.calendarSaved, r.spotCalSaved)
	}
	draft("C")
	r.confirmWorkbenchCalendar()
	draft("D")
	r.confirmWorkbenchCalendar() // while C is still being saved
	r.confirmSpotlightCalendar()
	r.h.Flush()
	if !r.calendarSaved || !r.spotCalSaved {
		t.Fatalf("D was not saved: canvas=%v spotlight=%v", r.calendarSaved, r.spotCalSaved)
	}
}

func TestUndoAfterRefining(t *testing.T) {
	r := newRig(t)
	r.triggerGlobalSpotlight()
	r.executeSpotlightAction(r.action(t, "rewrite"), "")
	r.h.Flush()
	if !r.applySpotlightReplace(false) {
		t.Fatal("Replace failed")
	}
	r.runSpotlightFollowup("shorter")
	r.h.Flush()
	if r.spotOutput != "out2" || !r.applySpotlightReplace(true) {
		t.Fatalf("Undo failed after a follow-up, output = %q", r.spotOutput)
	}
	if !r.applySpotlightReplace(false) || r.bridge.applied != "out2" {
		t.Fatalf("Replace with the refined text wrote %q", r.bridge.applied)
	}
	// Another action on the same selection can still be undone and applied.
	r.executeSpotlightAction(r.action(t, "make-concise"), "")
	r.h.Flush()
	if !r.applySpotlightReplace(true) || !r.applySpotlightReplace(false) || r.bridge.applied != "out3" {
		t.Fatalf("after a second action the field holds %q", r.bridge.applied)
	}
}

func TestConnectionTestKeepsTheKeyLoad(t *testing.T) {
	t.Setenv("OPENCODE_API_KEY", "")
	r := newRig(t)
	r.apiKey = ""
	kernel.Go(r.ctx, &r.secretTask, func(context.Context) (string, error) { return "stored", nil },
		func(key string, _ error) { r.apiKey = key })
	r.testProviderConnection()
	r.h.Flush()
	if r.apiKey != "stored" {
		t.Fatal("Test Connection dropped the key being loaded")
	}
}

func TestOpenPathFailureShows(t *testing.T) {
	r := newRig(t)
	r.bridge.openErr = errors.New("no such file")
	s := proactive.Suggestion{ActionID: "os-open-path", Title: "Open File Path", Kind: proactive.ActionOS, FilePath: "/x/y.go"}
	r.triggerGlobalSpotlight()
	r.executeSpotlightSuggestion(s)
	r.runWorkbenchSuggestion(s)
	r.h.Flush()
	if r.spotStage != spotResult || r.spotErr != "no such file" || !slices.Contains(r.host.Toasts, "Couldn't open path") {
		t.Fatalf("stage=%v err=%q toasts=%q", r.spotStage, r.spotErr, r.host.Toasts)
	}
	r.bridge.openErr = nil
	r.triggerGlobalSpotlight()
	r.executeSpotlightSuggestion(s)
	r.h.Flush()
	if r.spotStage != spotOff {
		t.Fatal("Spotlight stays open after the path opened")
	}
}

func TestRecipeSettingsApply(t *testing.T) {
	r := newRig(t)
	a := r.action(t, "fix-grammar")
	a.OutputMode, a.AppBoost = proactive.OutputCopy, []string{"slack"}
	if err := r.db.SaveAction(a); err != nil {
		t.Fatal(err)
	}
	r.reloadActions()
	r.triggerGlobalSpotlight()
	r.spotSuggestions = nil
	var boosted []string
	for _, row := range r.buildSpotlightRows("")[:3] {
		boosted = append(boosted, row.action.ID)
	}
	if !slices.Contains(boosted, "fix-grammar") {
		t.Errorf("first rows in Slack = %q, want fix-grammar among them", boosted)
	}
	r.executeSpotlightAction(a, "")
	r.h.Flush()
	if r.host.Copied != "out1" || !r.spotCopied {
		t.Errorf("Spotlight copied %q", r.host.Copied)
	}
	r.inputText = "text"
	r.runWorkbenchAction(a)
	r.h.Flush()
	if r.host.Copied != "out2" {
		t.Errorf("Canvas copied %q", r.host.Copied)
	}
	r.runWorkbenchAction(r.action(t, "rewrite"))
	r.h.Flush()
	if r.host.Copied != "out2" {
		t.Errorf("an action not set to copy copied %q", r.host.Copied)
	}
}

func TestHistoryFilterFollowsRenames(t *testing.T) {
	r := newRig(t)
	r.inputText = "text"
	a := r.action(t, "rewrite")
	r.runWorkbenchAction(a)
	r.h.Flush()
	r.recordHistory(proactive.Action{ID: "proposed-budget", Name: "Budget"}, "Koto", "in", "out", "m", 1)
	a.Name = "My Rewrite"
	if err := r.db.SaveAction(a); err != nil {
		t.Fatal(err)
	}
	r.reloadActions()
	labels, ids := r.historyFilters()
	if !slices.Equal(labels, []string{"All", "Budget", "My Rewrite"}) || !slices.Equal(ids, []string{"", "proposed-budget", "rewrite"}) {
		t.Fatalf("filters = %q, %q", labels, ids)
	}
	r.histFilter = "rewrite"
	r.reloadHistory()
	if len(r.history) != 1 || r.history[0].ActionName != "Ghost Rewrite" {
		t.Fatalf("history = %+v", r.history)
	}
	_ = r.db.ClearHistory(false)
	r.reloadHistory()
	if r.histFilter != "" {
		t.Fatalf("filter %q outlived its entries", r.histFilter)
	}
}

func TestStreamToJoinsUpdates(t *testing.T) {
	r := newRig(t)
	var shown []string
	var task kernel.Task
	kernel.Go(r.ctx, &task, func(context.Context) (struct{}, error) {
		show := streamTo(&r.ctx.Scope, func(s string) { shown = append(shown, s) })
		for i := range 1000 {
			show(fmt.Sprint(i))
		}
		time.Sleep(3 * streamInterval)
		return struct{}{}, nil
	}, func(struct{}, error) {})
	r.h.Flush()
	if len(shown) == 0 || len(shown) > 3 || shown[len(shown)-1] != "999" {
		t.Fatalf("shown = %q, want a few updates that end with the last text", shown)
	}
}

func TestReplaceAndUndoNameTheOriginalAfterSourceEdit(t *testing.T) {
	r := newRig(t)
	r.triggerGlobalSpotlight()
	r.spotSel.Text = "edited source"
	r.executeSpotlightAction(r.action(t, "rewrite"), "")
	r.h.Flush()
	if !r.applySpotlightReplace(false) || !r.applySpotlightReplace(true) {
		t.Fatal("replace or undo failed")
	}
	if !slices.Equal(r.bridge.sources, []string{"original", "original"}) {
		t.Fatalf("sources = %q", r.bridge.sources)
	}
}

func TestCalendarResultMovesToCanvas(t *testing.T) {
	for _, saving := range []bool{false, true} {
		r := newRig(t)
		r.triggerGlobalSpotlight()
		r.spotStage, r.spotOutput, r.spotElapsedMs = spotResult, "{}", 12
		r.spotHasCal, r.spotCalDraft = true, proactive.CalendarDraft{Title: "Meet"}
		if saving {
			r.confirmSpotlightCalendar()
		}
		r.keepSelectionResult()
		if !r.hasCalendar || r.calendarDraft.Title != "Meet" || r.elapsedMs != 12 {
			t.Fatalf("saving=%v: canvas lost the result: %v %+v", saving, r.hasCalendar, r.calendarDraft)
		}
		if saving && (r.calTask == nil || !r.calTask.Running()) {
			t.Fatal("canvas could add the event twice")
		}
		r.h.Flush()
		if r.calendarSaved != saving {
			t.Fatalf("saving=%v: calendarSaved=%v", saving, r.calendarSaved)
		}
	}
}

func TestCommandsShowAHiddenPanel(t *testing.T) {
	for _, id := range []string{"proactive.tab.run", "proactive.tab.recipes", "proactive.tab.history", "proactive.ocr"} {
		r := newRig(t)
		r.host.Hidden = true
		for _, e := range kernel.Items(r.ctx, kernel.Commands) {
			if e.ID == id {
				e.Value.Run()
			}
		}
		r.h.Flush()
		if r.host.Hidden {
			t.Errorf("%s left the panel hidden", id)
		}
	}
}

func TestAskWithNothingSelected(t *testing.T) {
	r := newRig(t)
	r.openSpotlightWithSelection(proactive.SelectionContext{}, platform.Point{})
	r.executeSpotlightAction(proactive.Action{}, "what is a monad?")
	r.h.Flush()
	body := r.lastBody.Load().(string)
	if !strings.Contains(body, "No text is selected") || !strings.Contains(body, "what is a monad?") || !strings.Contains(body, "render_magic_ink") {
		t.Fatalf("ask sent %s", body)
	}
	if r.spotOutput != "out1" || r.spotMode != proactive.OutputShow || r.spotDiffSpans != nil {
		t.Fatalf("output=%q err=%q mode=%v diff=%v", r.spotOutput, r.spotErr, r.spotMode, r.spotDiffSpans)
	}
	r.runSpotlightFollowup("shorter")
	r.h.Flush()
	if body := r.lastBody.Load().(string); r.spotOutput != "out2" || !strings.Contains(body, "out1") || !strings.Contains(body, "what is a monad?") {
		t.Fatalf("follow-up output=%q sent %s", r.spotOutput, body)
	}
}
