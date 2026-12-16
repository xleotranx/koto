// Package agent wraps github.com/Pi-in-Go/PiG so Koto's proactive agent loop
// and tool definitions stay isolated behind Koto-native types.
package agent

import (
	"context"
	"errors"
	"net/http"
	"slices"
	"strings"
	"sync"
	"time"

	"koto/internal/contract/proactive"
	"koto/internal/llm"

	pigagent "github.com/Pi-in-Go/PiG/agent"
	"github.com/Pi-in-Go/PiG/ai"
)

const defaultProviderID = "opencode-go"

// ToolStep represents a single tool invocation observed during an agent run.
type ToolStep struct {
	ID     string
	Name   string
	Label  string
	Status string // "running" | "done" | "error"
}

// Request configures a PiG proactive agent run.
type Request struct {
	BaseURL      string
	APIKey       string
	ProviderID   string
	Model        string
	SystemPrompt string
	UserText     string
	AppName      string
	Writable     bool
	Today        string
	EnableTools  bool
	// Files lists local paths referenced by the user's selection. Only these
	// can be read by read_local_file.
	Files []string
	// URLs lists web addresses the user referenced. Only these can be
	// fetched by fetch_url.
	URLs []string
}

// Callbacks receives live streaming deltas and tool-execution progress.
type Callbacks struct {
	OnDelta func(fullText string)
	OnSteps func(steps []ToolStep)
}

// Outcome captures the final text and any structured proactive artifacts created
// by tools during the run.
type Outcome struct {
	Text         string
	ElapsedMs    int
	Steps        []ToolStep
	MagicInkKind string
	MagicInkRaw  string
	Calendar     *proactive.CalendarDraft
	Replacement  string
}

// Runner executes multi-step proactive agent loops powered by PiG.
type Runner struct {
	HTTPClient *http.Client
}

// NewRunner returns a Runner whose tools reach public addresses only.
func NewRunner() *Runner {
	return &Runner{
		HTTPClient: newPublicHTTPClient(12 * time.Second),
	}
}

// Run executes req through PiG's agent loop and returns the final Outcome.
func (r *Runner) Run(ctx context.Context, req Request, cb Callbacks) (Outcome, error) {
	baseURL := normalizeBaseURL(req.BaseURL)
	if strings.TrimSpace(req.APIKey) == "" && !llm.IsLocalURL(baseURL) {
		return Outcome{}, errors.New("missing API key: configure one in Settings -> AI Provider or set OPENCODE_API_KEY")
	}
	modelID := strings.TrimSpace(req.Model)
	if modelID == "" {
		modelID = llm.DefaultModel
	}
	providerID := strings.TrimSpace(req.ProviderID)
	if providerID == "" {
		providerID = defaultProviderID
	}

	provider := ai.NewOpenAIProvider(ai.OpenAIConfig{
		APIKey:       strings.TrimSpace(req.APIKey),
		Model:        modelID,
		BaseURL:      baseURL,
		ProviderID:   providerID,
		ExtraHeaders: map[string]string{"x-opencode-session": llm.SessionID()},
	})
	model := &ai.Model{
		ID:       modelID,
		Provider: provider,
		ProviderMeta: ai.ProviderMetadata{
			ProviderID: providerID,
			API:        ai.APIOpenAICompletions,
			BaseURL:    baseURL,
		},
	}

	state := &toolState{httpClient: r.HTTPClient}
	var tools []pigagent.AgentTool
	if req.EnableTools {
		tools = buildTools(state, req.Files, req.URLs)
	}

	var (
		mu      sync.Mutex
		steps   []ToolStep
		accText strings.Builder
	)
	snapshotSteps := func() []ToolStep {
		cp := make([]ToolStep, len(steps))
		copy(cp, steps)
		return cp
	}

	apiKey := strings.TrimSpace(req.APIKey)
	if apiKey == "" && llm.IsLocalURL(baseURL) {
		apiKey = "ollama"
	}

	ag, err := pigagent.NewAgent(pigagent.AgentOptions{
		Model:        model,
		SystemPrompt: req.SystemPrompt,
		Tools:        tools,
		MaxTurns:     6,
		StreamFn:     ai.StreamSimple,
		GetAPIKey:    func(string) (string, error) { return apiKey, nil },
		OnEvent: func(ev pigagent.AgentEvent) {
			switch e := ev.(type) {
			case pigagent.MessageUpdateEvent:
				if td, ok := e.AssistantMessageEvent.(ai.TextDeltaEvent); ok && td.Delta != "" {
					mu.Lock()
					accText.WriteString(td.Delta)
					snap := accText.String()
					mu.Unlock()
					if cb.OnDelta != nil {
						cb.OnDelta(snap)
					}
				}
			case pigagent.ToolExecutionStartEvent:
				lbl := e.ToolLabel
				if lbl == "" {
					lbl = e.ToolName
				}
				mu.Lock()
				steps = append(steps, ToolStep{
					ID:     e.ToolCallID,
					Name:   e.ToolName,
					Label:  lbl,
					Status: "running",
				})
				snap := snapshotSteps()
				mu.Unlock()
				if cb.OnSteps != nil {
					cb.OnSteps(snap)
				}
			case pigagent.ToolExecutionEndEvent:
				mu.Lock()
				for i := range steps {
					if steps[i].ID == e.ToolCallID {
						if e.IsError {
							steps[i].Status = "error"
						} else {
							steps[i].Status = "done"
						}
						break
					}
				}
				snap := snapshotSteps()
				mu.Unlock()
				if cb.OnSteps != nil {
					cb.OnSteps(snap)
				}
			}
		},
	})
	if err != nil {
		return Outcome{}, err
	}

	start := time.Now()
	if err := ag.Prompt(ctx, req.UserText); err != nil {
		return Outcome{}, err
	}
	elapsed := int(time.Since(start).Milliseconds())

	msgs := ag.MessagesSnapshot()
	if last := lastAssistant(msgs); last != nil && last.StopReason == ai.StopReasonError {
		msg := strings.TrimSpace(last.ErrorMessage)
		if msg == "" {
			msg = "agent request failed"
		}
		return Outcome{}, errors.New(msg)
	}

	finalText := strings.TrimSpace(lastAssistantText(msgs))
	mu.Lock()
	if finalText == "" {
		finalText = strings.TrimSpace(accText.String())
	}
	finalSteps := snapshotSteps()
	mu.Unlock()

	state.mu.Lock()
	out := Outcome{
		Text:         finalText,
		ElapsedMs:    elapsed,
		Steps:        finalSteps,
		MagicInkKind: state.magicKind,
		MagicInkRaw:  state.magicRaw,
		Calendar:     state.calendar,
		Replacement:  state.replacement,
	}
	state.mu.Unlock()

	if out.Text == "" && out.Replacement != "" {
		out.Text = out.Replacement
	}
	if out.Text == "" && out.MagicInkRaw == "" && out.Calendar == nil {
		return Outcome{}, errors.New("the provider returned an empty response: check the base URL and model")
	}
	return out, nil
}

func normalizeBaseURL(raw string) string {
	u := strings.TrimSpace(raw)
	if u == "" {
		u = llm.DefaultBaseURL
	}
	u = strings.TrimRight(u, "/")
	u = strings.TrimSuffix(u, "/chat/completions")
	return u
}

func lastAssistant(msgs []pigagent.AgentMessage) *pigagent.AssistantMessage {
	for _, msg := range slices.Backward(msgs) {
		if msg.Assistant != nil {
			return msg.Assistant
		}
	}
	return nil
}

func lastAssistantText(msgs []pigagent.AgentMessage) string {
	for _, msg := range slices.Backward(msgs) {
		if msg.Assistant == nil {
			continue
		}
		var b strings.Builder
		for _, c := range msg.Assistant.Content {
			if tc, ok := c.(ai.TextContent); ok {
				b.WriteString(tc.Text)
			}
		}
		if s := strings.TrimSpace(b.String()); s != "" {
			return s
		}
	}
	return ""
}
