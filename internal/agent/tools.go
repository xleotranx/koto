package agent

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"time"

	"koto/internal/contract/proactive"

	pigagent "github.com/Pi-in-Go/PiG/agent"
	"github.com/Pi-in-Go/PiG/ai"
)

type toolState struct {
	mu          sync.Mutex
	httpClient  *http.Client
	magicKind   string
	magicRaw    string
	calendar    *proactive.CalendarDraft
	replacement string
}

type simpleTool struct {
	name   string
	label  string
	schema ai.ToolSchema
	exec   func(ctx context.Context, params json.RawMessage) (string, error)
}

func (t *simpleTool) Name() string                          { return t.name }
func (t *simpleTool) Label() string                         { return t.label }
func (t *simpleTool) Schema() ai.ToolSchema                 { return t.schema }
func (t *simpleTool) ExecutionMode() pigagent.ToolExecutionMode { return pigagent.ToolModeSequential }

func (t *simpleTool) Execute(ctx context.Context, _ string, params json.RawMessage, _ pigagent.ToolUpdateCallback) (pigagent.AgentToolResult, error) {
	out, err := t.exec(ctx, params)
	if err != nil {
		return pigagent.AgentToolResult{
			Content: []ai.ToolResultMessageContent{ai.TextContent{Text: err.Error()}},
			IsError: true,
		}, err
	}
	return pigagent.AgentToolResult{
		Content: []ai.ToolResultMessageContent{ai.TextContent{Text: out}},
	}, nil
}

func buildTools(st *toolState) []pigagent.AgentTool {
	return []pigagent.AgentTool{
		newFetchURLTool(st),
		newReadFileTool(),
		newMagicInkTool(st),
		newCalendarTool(st),
		newReplaceTool(st),
	}
}

var (
	reScriptStyle = regexp.MustCompile(`(?is)<(script|style|noscript)[^>]*>.*?</(script|style|noscript)>`)
	reHTMLTags    = regexp.MustCompile(`(?s)<[^>]+>`)
)

func newFetchURLTool(st *toolState) pigagent.AgentTool {
	return &simpleTool{
		name:  "fetch_url",
		label: "Fetch URL",
		schema: ai.ToolSchema{
			Name:        "fetch_url",
			Description: "Fetch readable text content from an http(s) URL referenced by the user.",
			Parameters: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"url": map[string]any{"type": "string", "description": "The http:// or https:// URL to fetch"},
				},
				"required": []string{"url"},
			},
		},
		exec: func(ctx context.Context, raw json.RawMessage) (string, error) {
			var args struct {
				URL string `json:"url"`
			}
			if err := json.Unmarshal(raw, &args); err != nil {
				return "", err
			}
			u := strings.TrimSpace(args.URL)
			if !strings.HasPrefix(u, "http://") && !strings.HasPrefix(u, "https://") {
				return "", errors.New("only http:// and https:// URLs are supported")
			}
			req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
			if err != nil {
				return "", err
			}
			req.Header.Set("User-Agent", "Koto/1.0")
			client := st.httpClient
			if client == nil {
				client = &http.Client{Timeout: 10 * time.Second}
			}
			resp, err := client.Do(req)
			if err != nil {
				return "", err
			}
			defer resp.Body.Close()
			if resp.StatusCode < 200 || resp.StatusCode >= 300 {
				return "", fmt.Errorf("HTTP %d fetching %s", resp.StatusCode, u)
			}
			body, err := io.ReadAll(io.LimitReader(resp.Body, 128*1024))
			if err != nil {
				return "", err
			}
			text := reScriptStyle.ReplaceAllString(string(body), " ")
			text = reHTMLTags.ReplaceAllString(text, " ")
			text = strings.Join(strings.Fields(text), " ")
			if len(text) > 12000 {
				text = text[:12000] + "..."
			}
			return text, nil
		},
	}
}

func newReadFileTool() pigagent.AgentTool {
	return &simpleTool{
		name:  "read_local_file",
		label: "Read File",
		schema: ai.ToolSchema{
			Name:        "read_local_file",
			Description: "Read up to 200 lines from a local file path referenced in text or stack traces.",
			Parameters: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"path":       map[string]any{"type": "string", "description": "Local file path"},
					"start_line": map[string]any{"type": "integer", "description": "1-based start line (default 1)"},
					"max_lines":  map[string]any{"type": "integer", "description": "Maximum lines to read (default 120, max 200)"},
				},
				"required": []string{"path"},
			},
		},
		exec: func(_ context.Context, raw json.RawMessage) (string, error) {
			var args struct {
				Path      string `json:"path"`
				StartLine int    `json:"start_line"`
				MaxLines  int    `json:"max_lines"`
			}
			if err := json.Unmarshal(raw, &args); err != nil {
				return "", err
			}
			p := strings.TrimSpace(args.Path)
			if strings.HasPrefix(p, "~/") {
				if home, err := os.UserHomeDir(); err == nil {
					p = filepath.Join(home, p[2:])
				}
			}
			data, err := os.ReadFile(p)
			if err != nil {
				return "", err
			}
			if len(data) > 64*1024 {
				data = data[:64*1024]
			}
			lines := strings.Split(string(data), "\n")
			start := max(1, args.StartLine)
			limit := args.MaxLines
			if limit <= 0 || limit > 200 {
				limit = 120
			}
			idx := start - 1
			if idx >= len(lines) {
				return "(past end of file)", nil
			}
			end := min(len(lines), idx+limit)
			var b strings.Builder
			for i := idx; i < end; i++ {
				fmt.Fprintf(&b, "%d: %s\n", i+1, lines[i])
			}
			return b.String(), nil
		},
	}
}

func newMagicInkTool(st *toolState) pigagent.AgentTool {
	return &simpleTool{
		name:  "render_magic_ink",
		label: "Magic Ink Widget",
		schema: ai.ToolSchema{
			Name:        "render_magic_ink",
			Description: "Render an interactive Magic Ink widget in Koto's WebView (checklist JSON, table JSON, SVG diagram, or HTML/CSS/JS fragment).",
			Parameters: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"kind": map[string]any{
						"type":        "string",
						"enum":        []string{"checklist", "table", "diagram", "widget"},
						"description": "Widget kind: checklist, table, diagram, or widget",
					},
					"content": map[string]any{
						"type":        "string",
						"description": "JSON for checklist/table, <svg> for diagram, or HTML fragment for widget",
					},
				},
				"required": []string{"kind", "content"},
			},
		},
		exec: func(_ context.Context, raw json.RawMessage) (string, error) {
			var args struct {
				Kind    string `json:"kind"`
				Content string `json:"content"`
			}
			if err := json.Unmarshal(raw, &args); err != nil {
				return "", err
			}
			preset := "magic-widget"
			switch strings.ToLower(strings.TrimSpace(args.Kind)) {
			case "checklist":
				preset = "magic-checklist"
			case "table":
				preset = "magic-table"
			case "diagram":
				preset = "magic-diagram"
			}
			st.mu.Lock()
			st.magicKind = preset
			st.magicRaw = args.Content
			st.mu.Unlock()
			return "Rendered " + preset + " widget.", nil
		},
	}
}

func newCalendarTool(st *toolState) pigagent.AgentTool {
	return &simpleTool{
		name:  "propose_calendar_event",
		label: "Prepare Calendar Event",
		schema: ai.ToolSchema{
			Name:        "propose_calendar_event",
			Description: "Prepare a 1-click confirmed Apple Calendar event card for the user.",
			Parameters: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"title":     map[string]any{"type": "string"},
					"start_iso": map[string]any{"type": "string", "description": "YYYY-MM-DD HH:MM:SS"},
					"end_iso":   map[string]any{"type": "string", "description": "YYYY-MM-DD HH:MM:SS"},
					"notes":     map[string]any{"type": "string"},
				},
				"required": []string{"title", "start_iso", "end_iso"},
			},
		},
		exec: func(_ context.Context, raw json.RawMessage) (string, error) {
			var d proactive.CalendarDraft
			if err := json.Unmarshal(raw, &d); err != nil {
				return "", err
			}
			if strings.TrimSpace(d.Title) == "" {
				return "", errors.New("title is required")
			}
			st.mu.Lock()
			st.calendar = &d
			st.mu.Unlock()
			return "Prepared calendar event: " + d.Title, nil
		},
	}
}

func newReplaceTool(st *toolState) pigagent.AgentTool {
	return &simpleTool{
		name:  "propose_replace",
		label: "Prepare Ghost Replace",
		schema: ai.ToolSchema{
			Name:        "propose_replace",
			Description: "Propose revised text for 1-click verified Ghost Replace & Word Diff.",
			Parameters: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"replacement": map[string]any{"type": "string", "description": "Clean replacement text"},
				},
				"required": []string{"replacement"},
			},
		},
		exec: func(_ context.Context, raw json.RawMessage) (string, error) {
			var args struct {
				Replacement string `json:"replacement"`
			}
			if err := json.Unmarshal(raw, &args); err != nil {
				return "", err
			}
			st.mu.Lock()
			st.replacement = args.Replacement
			st.mu.Unlock()
			return "Prepared replacement text.", nil
		},
	}
}
