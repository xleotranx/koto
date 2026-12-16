package agent

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
)

func ssePayload(t *testing.T, v any) string {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func TestRunnerMultiTurnToolLoop(t *testing.T) {
	var turn atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		n := turn.Add(1)
		if n == 1 {
			checklistArgs := `{"kind":"checklist","content":"{\"items\":[{\"text\":\"Ship PiG\",\"checked\":false}]}"}`
			calArgs := `{"title":"Launch Sync","start_iso":"2026-12-17 15:00:00","end_iso":"2026-12-17 16:00:00","notes":"Review checklist"}`
			chunk1 := map[string]any{
				"id": "1",
				"choices": []any{map[string]any{
					"index": 0,
					"delta": map[string]any{
						"role": "assistant",
						"tool_calls": []any{
							map[string]any{"index": 0, "id": "call_1", "type": "function", "function": map[string]any{"name": "render_magic_ink", "arguments": checklistArgs}},
							map[string]any{"index": 1, "id": "call_2", "type": "function", "function": map[string]any{"name": "propose_calendar_event", "arguments": calArgs}},
						},
					},
				}},
			}
			chunk2 := map[string]any{
				"id":      "1",
				"choices": []any{map[string]any{"index": 0, "delta": map[string]any{}, "finish_reason": "tool_calls"}},
			}
			_, _ = fmt.Fprintf(w, "data: %s\n\ndata: %s\n\ndata: [DONE]\n\n", ssePayload(t, chunk1), ssePayload(t, chunk2))
			return
		}
		chunk := map[string]any{
			"id":      "2",
			"choices": []any{map[string]any{"index": 0, "delta": map[string]any{"role": "assistant", "content": "Done! Created checklist and calendar draft."}, "finish_reason": "stop"}},
		}
		_, _ = fmt.Fprintf(w, "data: %s\n\ndata: [DONE]\n\n", ssePayload(t, chunk))
	}))
	defer srv.Close()

	var deltas []string
	var stepCounts []int
	runner := NewRunner()
	out, err := runner.Run(context.Background(), Request{
		BaseURL:      srv.URL,
		APIKey:       "test-key",
		Model:        "deepseek-v4.1-flash",
		SystemPrompt: "Be proactive.",
		UserText:     "Ship PiG and meet tomorrow at 3pm",
		EnableTools:  true,
	}, Callbacks{
		OnDelta: func(full string) { deltas = append(deltas, full) },
		OnSteps: func(steps []ToolStep) { stepCounts = append(stepCounts, len(steps)) },
	})
	if err != nil {
		t.Fatalf("Run error: %v", err)
	}
	if out.Text != "Done! Created checklist and calendar draft." {
		t.Fatalf("out.Text = %q", out.Text)
	}
	if len(out.Steps) != 2 || out.Steps[0].Status != "done" || out.Steps[1].Status != "done" {
		t.Fatalf("out.Steps = %+v", out.Steps)
	}
	if out.MagicInkKind != "magic-checklist" || out.MagicInkRaw == "" {
		t.Fatalf("expected magic-checklist output, got kind=%q raw=%q", out.MagicInkKind, out.MagicInkRaw)
	}
	if out.Calendar == nil || out.Calendar.Title != "Launch Sync" {
		t.Fatalf("expected calendar draft, got %+v", out.Calendar)
	}
	if len(deltas) == 0 || len(stepCounts) == 0 {
		t.Fatalf("expected callbacks, deltas=%d steps=%d", len(deltas), len(stepCounts))
	}
}

func TestRunnerRejectsAnEmptyResponse(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/html")
		_, _ = w.Write([]byte("<html>Log in to the network</html>"))
	}))
	defer srv.Close()
	out, err := NewRunner().Run(context.Background(), Request{BaseURL: srv.URL, APIKey: "k", UserText: "hi"}, Callbacks{})
	if err == nil {
		t.Fatalf("Run = %+v, want an error", out)
	}
}
