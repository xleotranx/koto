package proactive

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"regexp"
	"slices"
	"strings"
	"time"

	"koto/internal/contract/proactive"
	"koto/internal/llm"
	"koto/internal/magicink"
	"koto/internal/widgetdata"

	"github.com/xleotranx/hako/builder"
	hakollm "github.com/xleotranx/hako/llm"
	"github.com/xleotranx/hako/miniapp"
	"github.com/xleotranx/wada-kit/kernel"
	"github.com/xleotranx/wada-kit/native"

	"github.com/egoist/mygo/ui"
)

func isOpenUIAction(act proactive.Action) bool {
	return act.Kind == proactive.ActionMagicInk && act.PresetID != "magic-diagram"
}

// isOpenUISource reports whether src looks like a valid OpenUI Lang program.
func isOpenUISource(src string) bool {
	t := strings.TrimSpace(src)
	if t == "" || strings.HasPrefix(t, "<") || strings.HasPrefix(t, "{") || !strings.Contains(t, "=") {
		return false
	}
	_, ok := miniapp.Check(t)
	return ok
}

func buildOpenUISystemPrompt(act proactive.Action, binding widgetdata.Binding) string {
	tools := kotoTools(binding)
	var b strings.Builder
	b.WriteString(miniapp.Prompt(tools...))
	b.WriteString("\nToday is ")
	b.WriteString(time.Now().Format(time.DateOnly))
	b.WriteString(".\n")
	b.WriteString(`
# Koto Desktop Widget Guidelines
- These apps run inside Koto's native desktop widget frames (starting around 340px wide) on Windows and macOS.
- Keep the layout compact, scannable, and uncluttered. Use single-column or 2-3 metric grids.
- Use Koto's native tools when they genuinely fit the user's content (for example, calendar.add for dates/meetings, file.open for file paths, speak for language flashcards/pronunciation, clipboard.read for quick utilities).
`)
	switch act.PresetID {
	case "magic-checklist":
		b.WriteString("- Build an interactive task checklist with Progress, an add-task Form, Open/Done/All segmented filter, toggleable Checkbox rows with delete buttons, and a Copy Markdown Button using @Copy.\n")
	case "magic-table":
		b.WriteString("- Build a sortable Table from the user's data with a search Input, Metric summary cards when numeric values exist, and a Copy CSV Button using @Copy(@Csv(...)).\n")
	default:
		b.WriteString("- Build the single-purpose native mini-app that serves the user's text best. Keep all extracted data in state.\n")
	}
	return b.String()
}

func buildOpenUIRequest(act proactive.Action, text, appName string) string {
	var b strings.Builder
	if strings.TrimSpace(appName) != "" && appName != "Koto" {
		b.WriteString("Source app: ")
		b.WriteString(appName)
		b.WriteString("\n")
	}
	// If the user customized the prompt on a non-standard Magic Ink action, include it.
	if act.PresetID != "magic-checklist" && act.PresetID != "magic-table" && act.PresetID != "magic-widget" && strings.TrimSpace(act.Prompt) != "" {
		b.WriteString(strings.TrimSpace(act.Prompt))
		b.WriteString("\n\n")
	}
	b.WriteString(text)
	return b.String()
}

func (p *Plugin) hakoBuilder(modelOverride string) builder.Builder {
	model := strings.TrimSpace(modelOverride)
	if model == "" {
		model = p.setModel.Get()
	}
	return builder.Builder{
		Client:  hakollm.NewClient(),
		BaseURL: p.setBaseURL.Get(),
		APIKey:  p.effectiveAPIKey(),
		Model:   model,
	}
}

func isBuilderKeyError(err error) bool {
	if err == nil {
		return false
	}
	if errors.Is(err, llm.ErrMissingKey) || errors.Is(err, llm.ErrInvalidKey) {
		return true
	}
	msg := strings.ToLower(err.Error())
	return strings.Contains(msg, "api key") || strings.Contains(msg, "401") || strings.Contains(msg, "unauthorized")
}

func (p *Plugin) runWorkbenchOpenUI(scope *kernel.Scope, act proactive.Action, text, appName string) {
	if strings.TrimSpace(p.effectiveAPIKey()) == "" && !llm.IsLocalURL(p.setBaseURL.Get()) {
		p.running = false
		p.outputNeedsKey = true
		p.outputErr = llm.ErrMissingKey.Error()
		return
	}

	p.wbFormat = "openui"
	p.wbWidget = ""
	p.wbState = ""
	p.wbAppHeight = 0
	p.wbApp = miniapp.New(p.newWorkbenchHost(), nil)

	var binding widgetdata.Binding
	if idx := slices.IndexFunc(p.desk, func(d *deskWidget) bool { return d.ID == p.deskTarget }); idx >= 0 {
		binding = widgetdata.Binding{Folder: p.desk[idx].Folder, DataFile: p.desk[idx].DataFile}
	}

	gen := p.runGen
	start := time.Now()
	b := p.hakoBuilder(act.ModelOverride)
	req := buildOpenUIRequest(act, text, appName)
	sys := buildOpenUISystemPrompt(act, binding)

	draw := streamTo(scope, func(src string) {
		if p.runGen == gen && p.running && p.wbApp != nil {
			p.wbApp.SetProgram(src, true)
		}
	})

	kernel.Go(scope, &p.runTask, func(ctx context.Context) (llmResult, error) {
		src, err := b.Build(ctx, builder.Job{
			Request: req,
			System:  sys,
			Drawing: draw,
			Usable: func(draft string) {
				scope.Post(func() {
					if p.runGen == gen && p.wbApp != nil {
						p.wbWidget = draft
						p.wbApp.SetProgram(draft, false)
					}
				})
			},
		})
		return llmResult{Text: src, ElapsedMs: int(time.Since(start).Milliseconds())}, err
	}, func(res llmResult, err error) {
		p.running = false
		if err != nil {
			p.outputNeedsKey = isBuilderKeyError(err)
			p.outputErr = friendlyLLMError(err)
			return
		}
		p.outputText = res.Text
		p.wbWidget = res.Text
		p.elapsedMs = res.ElapsedMs
		if p.wbApp != nil {
			p.wbApp.SetProgram(res.Text, false)
			if title := p.wbApp.Title(); title != "" {
				p.activeTitle = title
			}
		}
		p.recordActionUsage(act.ID)
		p.recordHistory(act, appName, text, res.Text, b.Model, res.ElapsedMs)
	})
}

func (p *Plugin) runWorkbenchOpenUIFollowup(instruction string) {
	q := strings.TrimSpace(instruction)
	if q == "" || p.wbApp == nil || strings.TrimSpace(p.wbWidget) == "" {
		return
	}
	if strings.TrimSpace(p.effectiveAPIKey()) == "" && !llm.IsLocalURL(p.setBaseURL.Get()) {
		p.outputNeedsKey = true
		p.outputErr = llm.ErrMissingKey.Error()
		return
	}

	p.cancelWorkbenchRun()
	p.runScope = p.ctx.NewScope()
	scope := p.runScope
	p.runGen++

	p.followupDraft = ""
	p.running = true
	p.outputErr = ""
	p.wbState = encodeWidgetState(p.wbApp.State())

	act, _ := p.findAction(p.selectedAction)
	var binding widgetdata.Binding
	if idx := slices.IndexFunc(p.desk, func(d *deskWidget) bool { return d.ID == p.deskTarget }); idx >= 0 {
		binding = widgetdata.Binding{Folder: p.desk[idx].Folder, DataFile: p.desk[idx].DataFile}
	}

	base := p.wbWidget
	origInput := p.inputText
	b := p.hakoBuilder(act.ModelOverride)
	sys := buildOpenUISystemPrompt(act, binding)
	start := time.Now()

	kernel.Go(scope, &p.runTask, func(ctx context.Context) (llmResult, error) {
		src, err := b.Build(ctx, builder.Job{
			Request: origInput,
			Base:    base,
			Change:  q,
			System:  sys,
		})
		return llmResult{Text: src, ElapsedMs: int(time.Since(start).Milliseconds())}, err
	}, func(res llmResult, err error) {
		p.running = false
		if err != nil {
			p.outputNeedsKey = isBuilderKeyError(err)
			p.outputErr = friendlyLLMError(err)
			return
		}
		p.outputText = res.Text
		p.wbWidget = res.Text
		p.elapsedMs = res.ElapsedMs
		if p.wbApp != nil {
			p.wbApp.SetProgram(res.Text, false)
			if title := p.wbApp.Title(); title != "" {
				p.activeTitle = title
			}
		}
	})
}

var (
	reOpenUIListDecl = regexp.MustCompile(`(?m)^\s*\$([A-Za-z_][A-Za-z0-9_]*)\s*=\s*(\[[^\r\n]*\])\s*$`)
	reUnquotedKey    = regexp.MustCompile(`([{,]\s*)([A-Za-z_][A-Za-z0-9_]*)(\s*:)`)
)

// detectOpenUIListState finds the primary list state variable and its current
// items. If the list has not been mutated yet in state, it attempts to parse
// the literal default array from src so existing items are never dropped.
func detectOpenUIListState(src string, state map[string]any) (varName string, items []any, ok bool) {
	if len(state) > 0 {
		keys := slices.Sorted(maps.Keys(state))
		fallback := ""
		for _, k := range keys {
			arr, isArr := state[k].([]any)
			if !isArr {
				continue
			}
			if len(arr) > 0 {
				return k, arr, true
			}
			if fallback == "" {
				fallback = k
			}
		}
		if fallback != "" {
			return fallback, state[fallback].([]any), true
		}
	}
	for _, m := range reOpenUIListDecl.FindAllStringSubmatch(src, -1) {
		name, lit := m[1], strings.TrimSpace(m[2])
		if lit == "[]" {
			return name, []any{}, true
		}
		if parsed, parsedOK := parseSimpleOpenUIArray(lit); parsedOK {
			return name, parsed, true
		}
	}
	return "", nil, false
}

func parseSimpleOpenUIArray(lit string) ([]any, bool) {
	var arr []any
	if json.Unmarshal([]byte(lit), &arr) == nil {
		return arr, true
	}
	quoted := reUnquotedKey.ReplaceAllString(lit, `$1"$2"$3`)
	if json.Unmarshal([]byte(quoted), &arr) == nil {
		return arr, true
	}
	return nil, false
}

func parseFeedAppend(raw string) (varName string, items []any, ok bool) {
	s := magicink.StripCodeFence(raw)
	var payload struct {
		Var    string `json:"var"`
		Append []any  `json:"append"`
	}
	if err := json.Unmarshal([]byte(s), &payload); err != nil {
		return "", nil, false
	}
	name := strings.TrimPrefix(strings.TrimSpace(payload.Var), "$")
	if name == "" || len(payload.Append) == 0 {
		return "", nil, false
	}
	return name, payload.Append, true
}

func appendToListState(existing, additions []any) []any {
	out := make([]any, 0, len(existing)+len(additions))
	out = append(out, existing...)

	hasID := false
	maxID := 0
	for _, it := range existing {
		m, ok := it.(map[string]any)
		if !ok {
			continue
		}
		if id, ok := numericID(m["id"]); ok {
			hasID = true
			if id > maxID {
				maxID = id
			}
		}
	}

	for _, it := range additions {
		if m, ok := it.(map[string]any); ok {
			cloned := maps.Clone(m)
			if hasID {
				if _, exists := cloned["id"]; !exists || cloned["id"] == nil {
					maxID++
					cloned["id"] = maxID
				}
			}
			out = append(out, cloned)
			continue
		}
		out = append(out, it)
	}
	return out
}

func numericID(v any) (int, bool) {
	switch n := v.(type) {
	case int:
		return n, true
	case int64:
		return int(n), true
	case float64:
		if n == float64(int(n)) {
			return int(n), true
		}
	}
	return 0, false
}

// feedSelectionToWidget incorporates newly selected text from any app into an
// existing pinned OpenUI desktop widget. When a list state variable can be
// detected, it tries a fast JSON state-append call first so d.Source stays
// untouched; otherwise it falls back to builder.Build (openui.Merge).
func (p *Plugin) feedSelectionToWidget(widgetID string, sel proactive.SelectionContext) {
	idx := slices.IndexFunc(p.desk, func(d *deskWidget) bool { return d.ID == widgetID })
	if idx < 0 {
		return
	}
	d := p.desk[idx]
	if d.Format != "openui" || d.app == nil {
		p.host.Toast(ui.Toast{Title: "Widget doesn't support live feeding", Description: "Only native Magic Ink widgets support Add to Widget.", Type: native.ToastInfo})
		return
	}
	if strings.TrimSpace(p.effectiveAPIKey()) == "" && !llm.IsLocalURL(p.setBaseURL.Get()) {
		p.openPanelForSelection(sel, p.triggerPt)
		p.outputNeedsKey = true
		p.outputErr = llm.ErrMissingKey.Error()
		return
	}

	appLabel := strings.TrimSpace(sel.AppName)
	if appLabel == "" {
		appLabel = "another app"
	}
	state := d.app.State()
	stateJSON := encodeWidgetState(state)
	listVar, existingItems, canFastAppend := detectOpenUIListState(d.Source, state)

	var change strings.Builder
	fmt.Fprintf(&change, "Incorporate this newly selected text from %s into the existing app (append to its main list/table or update its data cleanly, keeping all existing items and controls intact):\n\n%s", appLabel, strings.TrimSpace(sel.Text))
	if stateJSON != "" {
		fmt.Fprintf(&change, "\n\nCurrent saved widget state (preserve existing records):\n%s", stateJSON)
	}

	binding := widgetdata.Binding{Folder: d.Folder, DataFile: d.DataFile}
	b := p.hakoBuilder("")
	sys := buildOpenUISystemPrompt(proactive.Action{Kind: proactive.ActionMagicInk, PresetID: "magic-widget"}, binding)
	base := d.Source
	origInput := d.Input
	if strings.TrimSpace(origInput) == "" {
		origInput = d.Title
	}
	client := p.llmClient
	baseURL := p.setBaseURL.Get()
	apiKey := p.effectiveAPIKey()
	model := p.setModel.Get()
	selText := strings.TrimSpace(sel.Text)
	p.host.Toast(ui.Toast{Title: "Adding to " + d.Title + "…", Type: native.ToastInfo})

	type feedResult struct {
		src       string
		appendVar string
		append    []any
		fast      bool
	}

	if d.host == nil {
		d.host = p.newDeskHost(d)
	}
	kernel.Go(d.host.scope, new(kernel.Task), func(ctx context.Context) (feedResult, error) {
		if canFastAppend {
			sample := existingItems
			if len(sample) > 2 {
				sample = sample[:2]
			}
			sampleJSON, _ := json.Marshal(sample)
			fastPrompt := fmt.Sprintf("You extract new item(s) from selected text to append to an existing app list.\nTarget variable: %q\nExisting item shape sample: %s\nReturn JSON ONLY matching the item shape: {\"var\":%q,\"append\":[...]}", listVar, string(sampleJSON), listVar)
			raw, _, err := client.Stream(ctx, llm.Request{
				BaseURL:   baseURL,
				APIKey:    apiKey,
				Model:     model,
				MaxTokens: 512,
				Messages: []llm.Message{
					{Role: "system", Content: fastPrompt},
					{Role: "user", Content: fmt.Sprintf("Source app: %s\n\n%s", appLabel, selText)},
				},
			}, nil)
			if err == nil {
				if v, items, ok := parseFeedAppend(raw); ok {
					return feedResult{appendVar: v, append: items, fast: true}, nil
				}
			}
		}
		src, err := b.Build(ctx, builder.Job{
			Request: origInput,
			Base:    base,
			Change:  change.String(),
			System:  sys,
		})
		return feedResult{src: src}, err
	}, func(res feedResult, err error) {
		if err != nil {
			p.deskError("Couldn't update "+d.Title, err)
			return
		}
		if !slices.Contains(p.desk, d) || d.app == nil {
			return
		}
		if res.fast {
			merged := maps.Clone(d.app.State())
			if merged == nil {
				merged = map[string]any{}
			}
			baseItems := existingItems
			if cur, ok := merged[res.appendVar].([]any); ok {
				baseItems = cur
			}
			merged[res.appendVar] = appendToListState(baseItems, res.append)
			d.app = miniapp.New(d.host, merged)
			d.app.SetProgram(d.Source, false)
			d.State = encodeWidgetState(merged)
		} else {
			d.Source = res.src
			d.app.SetProgram(res.src, false)
			d.State = encodeWidgetState(d.app.State())
		}
		p.saveDeskWidget(d)
		if d.win != nil {
			d.win.Invalidate()
		}
		p.host.Toast(ui.Toast{Title: "Added to " + d.Title, Type: native.ToastSuccess})
	})
}
