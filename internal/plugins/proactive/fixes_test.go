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

type rig struct {
	*Plugin
	h        *kerneltest.Harness
	host     *kittest.Host
	bridge   *fakeBridge
	lastBody atomic.Value
	answer   atomic.Value // replaces out1, out2 and so on
}

// newRig starts the plugin with a provider that answers out1, out2 and so on.
func newRig(t *testing.T) *rig {
	t.Helper()
	r := &rig{host: &kittest.Host{}, bridge: &fakeBridge{}}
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
	a := r.action(t, "magic-diagram")
	a.Prompt += " Answer in {{app}} style."
	r.runWorkbenchAction(a)
	r.h.Flush()
	if body := r.lastBody.Load().(string); !strings.Contains(body, "Answer in Koto style.") || strings.Count(body, "self-contained inline") != 1 {
		t.Errorf("edited recipe sent %s", body)
	}
	_ = r.setLangA.Set("Japanese")
	_ = r.setLangB.Set("English")
	r.runWorkbenchAction(r.action(t, "translate"))
	r.h.Flush()
	if body := r.lastBody.Load().(string); !strings.Contains(body, "Japanese") || !strings.Contains(body, "English") {
		t.Errorf("translate did not expand language pair: %s", body)
	}
}

func TestCalendarSaveStaysWithItsRun(t *testing.T) {
	r := newRig(t)
	draft := func(title string) {
		r.resetWorkbenchOutcome()
		r.hasCalendar, r.calendarDraft = true, proactive.CalendarDraft{Title: title}
	}
	draft("A")
	r.confirmWorkbenchCalendar()
	draft("B")
	r.h.Flush()
	if r.calendarResult != platform.CalendarPending {
		t.Fatal("B shows A's event as its own")
	}
	draft("C")
	r.confirmWorkbenchCalendar()
	draft("D")
	r.confirmWorkbenchCalendar() // while C is still being saved
	r.h.Flush()
	if r.calendarResult != platform.CalendarAdded {
		t.Fatal("D was not saved")
	}
}

func TestCalendarImportCanBeReopened(t *testing.T) {
	r := newRig(t)
	r.bridge.calendarImport = true
	r.hasCalendar = true
	r.calendarDraft.Title = "Design review"
	r.confirmWorkbenchCalendar()
	firstTask := r.calTask
	r.h.Flush()
	if r.calendarResult != platform.CalendarImportOpened ||
		!slices.Contains(r.host.Toasts, "Calendar file opened") || slices.Contains(r.host.Toasts, "Calendar event added") {
		t.Fatalf("calendar result = %v, toasts = %v", r.calendarResult, r.host.Toasts)
	}
	r.confirmWorkbenchCalendar()
	if r.calTask == firstTask {
		t.Fatal("an import handoff prevented reopening the calendar file")
	}
	r.h.Flush()
}

func TestEnvironmentKeyOverridesSavedKey(t *testing.T) {
	t.Setenv("OPENCODE_API_KEY", "")
	r := newRig(t)
	stored := r.apiKey
	if stored == "" {
		t.Fatal("the test fixture has no saved key")
	}
	t.Setenv("OPENCODE_API_KEY", "  env-key  ")
	for _, edit := range []string{"new-key", ""} {
		if err := r.saveSecretKey(edit); err == nil {
			t.Fatal("saved-key edit accepted during environment override")
		}
		if r.effectiveAPIKey() != "env-key" || r.apiKey != stored {
			t.Fatal("the edit changed the stored or active key")
		}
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
	r.runWorkbenchSuggestion(s)
	r.h.Flush()
	if !slices.Contains(r.host.Toasts, "Couldn't open path") {
		t.Fatalf("toasts=%q", r.host.Toasts)
	}
}

func TestRecipeSettingsApply(t *testing.T) {
	r := newRig(t)
	a := r.action(t, "fix-grammar")
	a.OutputMode = proactive.OutputCopy
	if err := r.db.SaveAction(a); err != nil {
		t.Fatal(err)
	}
	r.reloadActions()
	r.inputText = "text"
	r.runWorkbenchAction(a)
	r.h.Flush()
	if r.host.Copied != "out1" {
		t.Errorf("Canvas copied %q", r.host.Copied)
	}
	r.runWorkbenchAction(r.action(t, "rewrite"))
	r.h.Flush()
	if r.host.Copied != "out1" {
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
	if len(r.history) != 1 || r.history[0].ActionName != "Improve" {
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

func TestCommandsShowAHiddenPanel(t *testing.T) {
	for _, id := range []string{"proactive.tab.run", "proactive.tab.history", "proactive.ocr"} {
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
