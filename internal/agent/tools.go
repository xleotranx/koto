package agent

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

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

func (t *simpleTool) Name() string                              { return t.name }
func (t *simpleTool) Label() string                             { return t.label }
func (t *simpleTool) Schema() ai.ToolSchema                     { return t.schema }
func (t *simpleTool) ExecutionMode() pigagent.ToolExecutionMode { return pigagent.ToolModeParallel }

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

func buildTools(st *toolState, allowedFiles, allowedURLs []string) []pigagent.AgentTool {
	tools := []pigagent.AgentTool{
		newMagicInkTool(st),
		newCalendarTool(st),
		newReplaceTool(st),
	}
	if len(allowedURLs) > 0 {
		tools = append(tools, newFetchURLTool(st, allowedURLs))
	}
	if len(allowedFiles) > 0 {
		tools = append(tools, newReadFileTool(allowedFiles))
	}
	return tools
}

// stripHTMLText extracts readable text from HTML in a single linear pass,
// skipping script/style/noscript blocks and collapsing whitespace up to maxLen bytes.
func stripHTMLText(body []byte, maxLen int) string {
	var out strings.Builder
	out.Grow(min(len(body), maxLen))
	n := len(body)
	i := 0
	pendingSpace := false
	inSkip := ""
	noMoreGT := false
	writeSpace := func() {
		if out.Len() > 0 && out.Len() < maxLen {
			pendingSpace = true
		}
	}
	for i < n && out.Len() < maxLen {
		b := body[i]
		if inSkip != "" {
			if b == '<' && i+2+len(inSkip) < n && body[i+1] == '/' && hasTagNameFold(body[i+2:], inSkip) {
				i += 2 + len(inSkip)
				for i < n && body[i] != '>' {
					i++
				}
				if i < n {
					i++
				}
				inSkip = ""
				writeSpace()
				continue
			}
			i++
			continue
		}
		if b == '<' {
			j := i + 1
			if j < n {
				switch {
				case hasTagNameFold(body[j:], "script"):
					inSkip = "script"
					i = j + 6
					for i < n && body[i] != '>' {
						i++
					}
					if i < n {
						i++
					}
					continue
				case hasTagNameFold(body[j:], "style"):
					inSkip = "style"
					i = j + 5
					for i < n && body[i] != '>' {
						i++
					}
					if i < n {
						i++
					}
					continue
				case hasTagNameFold(body[j:], "noscript"):
					inSkip = "noscript"
					i = j + 8
					for i < n && body[i] != '>' {
						i++
					}
					if i < n {
						i++
					}
					continue
				}
			}
			end := -1
			if !noMoreGT {
				if offset := bytes.IndexByte(body[j:], '>'); offset >= 0 {
					end = j + offset
				} else {
					noMoreGT = true
				}
			}
			if end >= 0 {
				i = end + 1
				writeSpace()
				continue
			}
		}
		if b == ' ' || b == '\t' || b == '\r' || b == '\n' || b == '\f' || b == '\v' {
			writeSpace()
			i++
			continue
		}
		if pendingSpace {
			out.WriteByte(' ')
			pendingSpace = false
			if out.Len() >= maxLen {
				break
			}
		}
		out.WriteByte(b)
		i++
	}
	truncated := i < n && out.Len() >= maxLen
	res := out.String()
	if truncated {
		for len(res) > 0 {
			start := len(res) - 1
			for start > 0 && !utf8.RuneStart(res[start]) {
				start--
			}
			if utf8.ValidString(res[start:]) {
				break
			}
			res = res[:start]
		}
		return res + "..."
	}
	return res
}

func hasTagNameFold(s []byte, tag string) bool {
	if len(s) < len(tag) {
		return false
	}
	for k := range len(tag) {
		c := s[k]
		if c >= 'A' && c <= 'Z' {
			c += 'a' - 'A'
		}
		if c != tag[k] {
			return false
		}
	}
	if len(s) == len(tag) {
		return true
	}
	next := s[len(tag)]
	return next == '>' || next == ' ' || next == '\t' || next == '\r' || next == '\n' || next == '/'
}

// newFetchURLTool only fetches allowedURLs: a URL the model composed could
// carry the user's text to whoever runs the server.
func newFetchURLTool(st *toolState, allowedURLs []string) pigagent.AgentTool {
	allowed := make(map[string]bool, len(allowedURLs))
	for _, raw := range allowedURLs {
		if key, ok := urlKey(raw); ok {
			allowed[key] = true
		}
	}
	return &simpleTool{
		name:  "fetch_url",
		label: "Fetch URL",
		schema: ai.ToolSchema{
			Name:        "fetch_url",
			Description: "Fetch readable text content from an http(s) URL in the user's text, written exactly as it is there.",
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
			u, ok := urlKey(args.URL)
			if !ok {
				return "", errors.New("only http:// and https:// URLs are supported")
			}
			if !allowed[u] {
				return "", errors.New("only URLs referenced in the user's text can be fetched")
			}
			req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
			if err != nil {
				return "", err
			}
			req.Header.Set("User-Agent", "Koto/1.0")
			client := st.httpClient
			if client == nil {
				client = newPublicHTTPClient(10 * time.Second)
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
			text := stripHTMLText(body, 12000)
			return text, nil
		},
	}
}

func expandHome(p string) string {
	if p == "~" || strings.HasPrefix(p, "~/") || strings.HasPrefix(p, `~\`) {
		if home, err := os.UserHomeDir(); err == nil {
			if p == "~" {
				return home
			}
			return filepath.Join(home, p[2:])
		}
	}
	return p
}

func samePath(a, b string) bool {
	ca, cb := filepath.Clean(a), filepath.Clean(b)
	if ca == cb || (runtime.GOOS == "windows" && strings.EqualFold(ca, cb)) {
		return true
	}
	aa, errA := filepath.Abs(a)
	bb, errB := filepath.Abs(b)
	if errA != nil || errB != nil {
		return false
	}
	return aa == bb || (runtime.GOOS == "windows" && strings.EqualFold(aa, bb))
}

func newReadFileTool(allowedFiles []string) pigagent.AgentTool {
	allowed := make([]string, 0, len(allowedFiles))
	for _, p := range allowedFiles {
		allowed = append(allowed, filepath.Clean(expandHome(strings.TrimSpace(p))))
	}
	return &simpleTool{
		name:  "read_local_file",
		label: "Read File",
		schema: ai.ToolSchema{
			Name:        "read_local_file",
			Description: "Read up to 200 lines from the local file path referenced in the selected text.",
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
			p := expandHome(strings.TrimSpace(args.Path))
			ok := false
			for _, a := range allowed {
				if samePath(p, a) {
					ok = true
					break
				}
			}
			if !ok {
				return "", errors.New("only file paths referenced in the selected text can be read")
			}
			f, err := os.Open(p)
			if err != nil {
				return "", err
			}
			defer func() { _ = f.Close() }()
			info, err := f.Stat()
			if err != nil {
				return "", err
			}
			if !info.Mode().IsRegular() {
				return "", errors.New("only regular files can be read")
			}
			data, err := io.ReadAll(io.LimitReader(f, 64*1024))
			if err != nil {
				return "", err
			}
			lines := strings.Split(string(data), "\n")
			start := max(1, args.StartLine)
			limit := args.MaxLines
			if limit <= 0 {
				limit = 120
			}
			if limit > 200 {
				limit = 200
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
			Description: "Prepare a 1-click confirmed Calendar event card for the user.",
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
