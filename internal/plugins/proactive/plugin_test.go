package proactive

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"koto/internal/contract/proactive"
	"koto/internal/llm"
	"koto/internal/platform"

	"github.com/egoist/mygo/ui"
	"github.com/xleotranx/wada-kit/kernel/kerneltest"
	"github.com/xleotranx/wada-kit/kittest"
	kitsettings "github.com/xleotranx/wada-kit/plugins/settings"
)

type fakeBridge struct {
	sel          platform.CapturedSelection
	replaced     bool
	undone       bool
	lastResult   string
	calendarHit  bool
	openedPath   string
	openedLine   int
	spokenText   string
	onDesktop    bool // what SetDesktopLevel set last
	overlayShown bool
}

func (f *fakeBridge) SupportsNative() bool { return true }
func (f *fakeBridge) CaptureSelection(bool) platform.CapturedSelection {
	return f.sel
}
func (f *fakeBridge) ReleaseTarget(uint64) {}
func (f *fakeBridge) ReplaceText(targetID uint64, source, result string, undo bool) bool {
	if targetID == 0 || targetID != f.sel.TargetID {
		return false
	}
	if undo {
		f.undone = true
		f.replaced = false
		return true
	}
	f.replaced = true
	f.lastResult = result
	return true
}
func (f *fakeBridge) StartMouseMonitor(func(platform.Point, bool, platform.CapturedSelection), func()) bool {
	return true
}
func (f *fakeBridge) StopMouseMonitor()                 {}
func (f *fakeBridge) SetMouseMonitorEnabled(bool)       {}
func (f *fakeBridge) SetOverlayVisible(v bool)          { f.overlayShown = v }
func (f *fakeBridge) CursorPos() platform.Point         { return platform.Point{X: 100, Y: 100} }
func (f *fakeBridge) SetDesktopLevel(_ uintptr, d bool) { f.onDesktop = d }
func (f *fakeBridge) AccessibilityTrusted() bool        { return true }
func (f *fakeBridge) RequestAccessibility()             {}
func (f *fakeBridge) ScreenCaptureTrusted() bool        { return true }
func (f *fakeBridge) RequestScreenCapture()             {}
func (f *fakeBridge) ScanScreenOCR(string, string) (string, error) {
	return "scanned text", nil
}
func (f *fakeBridge) Speak(text, _ string) bool {
	f.spokenText = text
	return true
}
func (f *fakeBridge) StopSpeaking() {}
func (f *fakeBridge) CreateCalendarEvent(_ context.Context, title, startISO, endISO, notes string) error {
	f.calendarHit = title != ""
	return nil
}
func (f *fakeBridge) OpenPath(path string, line int) error {
	f.openedPath = path
	f.openedLine = line
	return nil
}

func TestParseProposedActions(t *testing.T) {
	raw := "```json\n{\"actions\":[{\"title\":\"Build Budget Table\",\"subtitle\":\"Compare costs\",\"kind\":\"magicink\",\"prompt\":\"Make a table\"}]}\n```"
	got, ok := ParseProposedActions(raw)
	if !ok || len(got) != 1 || got[0].Kind != proactive.ActionMagicInk {
		t.Fatalf("ParseProposedActions = %+v, ok=%v", got, ok)
	}
}

func TestProactivePluginLifecycleAndFlows(t *testing.T) {
	mode := "stream"
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		if mode == "triage" {
			_, _ = fmt.Fprintln(w, `data: {"choices":[{"delta":{"content":"{\"actions\":[{\"title\":\"Turn into Checklist\",\"subtitle\":\"Actionable items\",\"kind\":\"magicink\",\"prompt\":\"Checklist\"}]}"}}]}`)
			_, _ = fmt.Fprintln(w, `data: [DONE]`)
			return
		}
		_, _ = fmt.Fprintln(w, `data: {"choices":[{"delta":{"content":"Polished "}}]}`)
		_, _ = fmt.Fprintln(w, `data: {"choices":[{"delta":{"content":"sentence."}}]}`)
		_, _ = fmt.Fprintln(w, `data: [DONE]`)
	}))
	defer srv.Close()

	host := &kittest.Host{}
	fb := &fakeBridge{
		sel: platform.CapturedSelection{
			Text:     "rough draft sentence",
			AppName:  "Notes",
			Writable: true,
			TargetID: 77,
		},
	}

	var inst *Plugin
	h := kerneltest.New(t, host.New, kerneltest.Keep(&inst, func() *Plugin {
		return New(WithBridge(fb), WithHeadless())().(*Plugin)
	}), kitsettings.New)

	if len(inst.actions) < 10 {
		t.Fatalf("expected seeded presets >= 10, got %d", len(inst.actions))
	}

	_ = inst.setBaseURL.Set(srv.URL)
	_ = inst.saveSecretKey("test-key")

	// 1. Canvas streaming execution + history recording
	inst.inputText = "rough draft sentence"
	act, ok := inst.findAction("rewrite")
	if !ok {
		t.Fatal("missing rewrite preset")
	}
	inst.runWorkbenchAction(act)
	h.Flush()

	if inst.outputText != "Polished sentence." {
		t.Fatalf("canvas output = %q, err=%q", inst.outputText, inst.outputErr)
	}
	if len(inst.history) == 0 || inst.history[0].OutputText != "Polished sentence." {
		t.Fatalf("expected history entry recorded, got %+v", inst.history)
	}

	// 2. AI Proactive Triage
	mode = "triage"
	inst.proposeSmartActions()
	h.Flush()
	if len(inst.proposed) != 1 || inst.proposed[0].Title != "Turn into Checklist" {
		t.Fatalf("expected proposed actions, got %+v, err=%q", inst.proposed, inst.triageErr)
	}
	mode = "stream"

	// 3. Spotlight Ghost Edit Replace & Undo
	inst.triggerGlobalSpotlight()
	if inst.spotStage != spotInput || inst.spotSel.Text != "rough draft sentence" {
		t.Fatalf("unexpected spotlight capture state: stage=%v sel=%+v", inst.spotStage, inst.spotSel)
	}
	inst.executeSpotlightAction(act, "")
	h.Flush()
	if inst.spotOutput != "Polished sentence." {
		t.Fatalf("spotlight output = %q, err=%q", inst.spotOutput, inst.spotErr)
	}
	if !inst.applySpotlightReplace(false) || !fb.replaced || fb.lastResult != "Polished sentence." {
		t.Fatalf("expected replace to succeed: replaced=%v last=%q", fb.replaced, fb.lastResult)
	}
	if !inst.applySpotlightReplace(true) || !fb.undone {
		t.Fatalf("expected undo replace to succeed: undone=%v", fb.undone)
	}

	// 4. PiG Proactive Agent multi-step tool loop
	var agentTurn atomic.Int32
	agentSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		if agentTurn.Add(1) == 1 {
			chkArgs := `{"kind":"checklist","content":"{\"items\":[{\"text\":\"Verify PiG\",\"checked\":false}]}"}`
			c1, _ := json.Marshal(map[string]any{
				"id": "a1",
				"choices": []any{map[string]any{
					"index": 0,
					"delta": map[string]any{
						"role": "assistant",
						"tool_calls": []any{
							map[string]any{"index": 0, "id": "c1", "type": "function", "function": map[string]any{"name": "render_magic_ink", "arguments": chkArgs}},
						},
					},
				}},
			})
			c2, _ := json.Marshal(map[string]any{
				"id":      "a1",
				"choices": []any{map[string]any{"index": 0, "delta": map[string]any{}, "finish_reason": "tool_calls"}},
			})
			_, _ = fmt.Fprintf(w, "data: %s\n\ndata: %s\n\ndata: [DONE]\n\n", c1, c2)
			return
		}
		doneChunk, _ := json.Marshal(map[string]any{
			"id":      "a2",
			"choices": []any{map[string]any{"index": 0, "delta": map[string]any{"role": "assistant", "content": "Checklist ready."}, "finish_reason": "stop"}},
		})
		_, _ = fmt.Fprintf(w, "data: %s\n\ndata: [DONE]\n\n", doneChunk)
	}))
	defer agentSrv.Close()

	_ = inst.setBaseURL.Set(agentSrv.URL)
	agAct, ok := inst.findAction("proactive-agent")
	if !ok {
		t.Fatal("missing proactive-agent preset")
	}
	inst.inputText = "Verify PiG integration"
	inst.runWorkbenchAction(agAct)
	h.Flush()
	if inst.outputText != "Checklist ready." || !strings.Contains(inst.wbWebViewHTML, "Verify PiG") {
		t.Fatalf("proactive-agent failed: out=%q err=%q htmlLen=%d", inst.outputText, inst.outputErr, len(inst.wbWebViewHTML))
	}
	if inst.conversation != nil {
		t.Fatalf("agent run must not keep the previous action's conversation, got %+v", inst.conversation)
	}
	_ = inst.setBaseURL.Set(srv.URL)

	// 5. 0ms Local JSON Suggestion
	inst.openSpotlightWithSelection(proactive.SelectionContext{
		Text:     `{"b":2,"a":1}`,
		Writable: true,
		TargetID: 77,
	}, platform.Point{X: 10, Y: 10})
	if len(inst.spotSuggestions) == 0 || inst.spotSuggestions[0].ActionID != "local-json-format" {
		t.Fatalf("expected local-json-format suggestion, got %+v", inst.spotSuggestions)
	}
	inst.spotErr = "old error"
	inst.spotHasCal = true
	inst.spotHistory = []llm.Message{{Role: "user", Content: "stale"}}
	inst.spotApplied = "still in the app"
	inst.executeSpotlightSuggestion(inst.spotSuggestions[0])
	if !strings.Contains(inst.spotOutput, "\n  \"a\": 1") {
		t.Fatalf("expected formatted JSON, got %q", inst.spotOutput)
	}
	if inst.spotErr != "" || inst.spotHasCal || inst.spotHistory != nil {
		t.Fatalf("local suggestion kept stale outcome: err=%q hasCal=%v history=%v", inst.spotErr, inst.spotHasCal, inst.spotHistory)
	}
	if inst.spotApplied != "still in the app" {
		t.Fatal("a new result must not forget what Undo takes back")
	}

	// 5. Smoke-render all views (empty demos + active suggestions + recipes + history + settings)
	for _, tc := range []struct {
		name string
		view func(*ui.Context)
		w, h int
	}{
		{"strip", inst.stripView, 900, 44},
		{"run-active", inst.workbenchView, 1000, 700},
		{"spotlight", inst.runView, 600, 341},
		{"trigger", inst.triggerView, 220, triggerHeight},
		{"provider", inst.settingsProviderView, 680, 500},
		{"capture", inst.settingsCaptureView, 680, 500},
	} {
		tt := ui.NewTester(tc.view, tc.w, tc.h)
		tt.Frame()
	}

	inst.endSelection()
	inst.inputText = ""
	inst.outputText = ""
	ttEmpty := ui.NewTester(inst.workbenchView, 1000, 700)
	ttEmpty.Frame()

	inst.activeTab = tabRecipes
	ttRec := ui.NewTester(inst.workbenchView, 1000, 700)
	ttRec.Frame()

	inst.activeTab = tabHistory
	ttHist := ui.NewTester(inst.workbenchView, 1000, 700)
	ttHist.Frame()
}

func TestAllowedURLsSkipModelWrittenPrompts(t *testing.T) {
	p := &Plugin{actions: []proactive.Action{{ID: "recipe"}}}
	const text, prompt = "read https://a.example/", "use https://b.example/"
	if got := p.allowedURLs(proactive.Action{ID: "recipe", Prompt: prompt}, text); len(got) != 2 {
		t.Errorf("saved recipe: got %q, want both URLs", got)
	}
	if got := p.allowedURLs(proactive.Action{ID: "proposed-x", Prompt: prompt}, text); len(got) != 1 || got[0] != "https://a.example/" {
		t.Errorf("proposed action: got %q, want only the URL in the text", got)
	}
}
