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
	"koto/internal/platform"

	"github.com/egoist/mygo/ui"
	"github.com/xleotranx/wada-kit/kernel/kerneltest"
	"github.com/xleotranx/wada-kit/kittest"
	kitsettings "github.com/xleotranx/wada-kit/plugins/settings"
)

type fakeBridge struct {
	calendarHit     bool
	calendarImport  bool
	openedPath      string
	openedLine      int
	openErr         error
	spokenText      string
	onDesktop       bool // what SetDesktopLevel set last
	captureSel      platform.CapturedSelection
	replacedTarget  uint64
	replacedSource  string
	replacedText    string
	replaceOK       bool
	releasedTargets []uint64
	ignoredBundles  []string
	monitorEnabled  bool
	overlayVisible  bool
	axChecks        int
	ocrChecks       int
	onSelect        func(pt platform.Point, upward bool, sel platform.CapturedSelection)
	onClickOutside  func()
}

func (f *fakeBridge) SupportsNative() bool { return true }
func (f *fakeBridge) CaptureSelection(bool) platform.CapturedSelection {
	return f.captureSel
}
func (f *fakeBridge) ReleaseTarget(targetID uint64) {
	f.releasedTargets = append(f.releasedTargets, targetID)
}
func (f *fakeBridge) ReplaceText(targetID uint64, source, result string, _ bool) bool {
	f.replacedTarget = targetID
	f.replacedSource = source
	f.replacedText = result
	return f.replaceOK
}
func (f *fakeBridge) StartMouseMonitor(onSelect func(pt platform.Point, upward bool, sel platform.CapturedSelection), onClickOutside func()) bool {
	f.onSelect = onSelect
	f.onClickOutside = onClickOutside
	return true
}
func (f *fakeBridge) StopMouseMonitor()                     {}
func (f *fakeBridge) SetMouseMonitorEnabled(enabled bool)   { f.monitorEnabled = enabled }
func (f *fakeBridge) SetIgnoredBundles(ids []string)        { f.ignoredBundles = append([]string(nil), ids...) }
func (f *fakeBridge) SetOverlayVisible(visible bool)        { f.overlayVisible = visible }
func (f *fakeBridge) CursorPos() platform.Point             { return platform.Point{X: 100, Y: 100} }
func (f *fakeBridge) SetDesktopLevel(_ uintptr, d bool)     { f.onDesktop = d }
func (f *fakeBridge) AccessibilityTrusted() bool            { f.axChecks++; return true }
func (f *fakeBridge) RequestAccessibility()                 {}
func (f *fakeBridge) ScreenCaptureTrusted() bool            { f.ocrChecks++; return true }
func (f *fakeBridge) RequestScreenCapture()                 {}
func (f *fakeBridge) ScanScreenOCR(string, string) (string, error) {
	return "scanned text", nil
}
func (f *fakeBridge) Speak(text, _ string) bool {
	f.spokenText = text
	return true
}
func (f *fakeBridge) StopSpeaking() {}
func (f *fakeBridge) CreateCalendarEvent(_ context.Context, title, startISO, endISO, notes string) (platform.CalendarResult, error) {
	f.calendarHit = title != ""
	if f.calendarImport {
		return platform.CalendarImportOpened, nil
	}
	return platform.CalendarAdded, nil
}
func (f *fakeBridge) OpenPath(path string, line int) error {
	f.openedPath = path
	f.openedLine = line
	return f.openErr
}

func TestProactivePluginLifecycleAndFlows(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = fmt.Fprintln(w, `data: {"choices":[{"delta":{"content":"Polished "}}]}`)
		_, _ = fmt.Fprintln(w, `data: {"choices":[{"delta":{"content":"sentence."}}]}`)
		_, _ = fmt.Fprintln(w, `data: [DONE]`)
	}))
	defer srv.Close()

	host := &kittest.Host{}
	fb := &fakeBridge{}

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

	// 2. PiG Proactive Agent multi-step tool loop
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

	// 3. Smoke-render all views (run, pill, dropdown, history, settings)
	for _, tc := range []struct {
		name string
		view func(*ui.Context)
		w, h int
	}{
		{"strip", inst.stripView, 560, 44},
		{"run-active", inst.workbenchView, 560, 520},
		{"pill", inst.pillView, 200, 34},
		{"dropdown", inst.dropdownView, 248, 300},
		{"actions-settings", inst.settingsActionsView, 680, 600},
		{"trigger-settings", inst.settingsTriggerView, 680, 500},
		{"provider", inst.settingsProviderView, 680, 500},
		{"general", inst.settingsGeneralView, 680, 500},
	} {
		tt := ui.NewTester(tc.view, tc.w, tc.h)
		tt.Frame()
	}

	inst.inputText = ""
	inst.outputText = ""
	ttEmpty := ui.NewTester(inst.workbenchView, 560, 520)
	ttEmpty.Frame()

	inst.activeTab = tabHistory
	ttHist := ui.NewTester(inst.workbenchView, 800, 680)
	ttHist.Frame()

	inst.editing = true
	inst.editDraft = inst.actions[0]
	ttEdit := ui.NewTester(inst.settingsActionsView, 680, 600)
	ttEdit.Frame()
	if err := ttEdit.Click("Cancel"); err != nil {
		t.Fatal(err)
	}
	ttEdit.Frame()
	if inst.editing {
		t.Fatal("expected Cancel to close action editor popup")
	}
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
