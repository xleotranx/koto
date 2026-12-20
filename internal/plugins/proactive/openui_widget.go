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
	"koto/internal/store"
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
	if p.deskTarget != "" {
		binding = widgetdata.Binding{Folder: p.deskFolderDraft, DataFile: p.deskFileDraft}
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
	reOpenUIListMut  = regexp.MustCompile(`@(?:Append|Update|UpdateAll|Remove)\(\s*\$([A-Za-z_][A-Za-z0-9_]*)`)
	reOpenUIListEach = regexp.MustCompile(`@Each\(\s*\$([A-Za-z_][A-Za-z0-9_]*)`)
	reUnquotedKey    = regexp.MustCompile(`([{,]\s*)([A-Za-z_][A-Za-z0-9_]*)(\s*:)`)
)

func openUIListNames(src string) (mutated, ordered []string) {
	orderedSeen := map[string]bool{}
	mutatedSeen := map[string]bool{}
	addOrdered := func(name string) {
		if name == "" || orderedSeen[name] {
			return
		}
		orderedSeen[name] = true
		ordered = append(ordered, name)
	}
	for _, m := range reOpenUIListMut.FindAllStringSubmatch(src, -1) {
		name := m[1]
		if name != "" && !mutatedSeen[name] {
			mutatedSeen[name] = true
			mutated = append(mutated, name)
		}
		addOrdered(name)
	}
	for _, m := range reOpenUIListEach.FindAllStringSubmatch(src, -1) {
		addOrdered(m[1])
	}
	for _, m := range reOpenUIListDecl.FindAllStringSubmatch(src, -1) {
		addOrdered(m[1])
	}
	return mutated, ordered
}

func openUIStateList(state map[string]any, name string) ([]any, bool) {
	if arr, ok := state["$"+name].([]any); ok {
		return arr, true
	}
	arr, ok := state[name].([]any)
	return arr, ok
}

func openUISourceList(src, name string) ([]any, bool) {
	for _, m := range reOpenUIListDecl.FindAllStringSubmatch(src, -1) {
		if m[1] != name {
			continue
		}
		lit := strings.TrimSpace(m[2])
		if lit == "[]" {
			return []any{}, true
		}
		if parsed, ok := parseSimpleOpenUIArray(lit); ok {
			return parsed, true
		}
	}
	return nil, false
}

func openUIListLooksObject(src, name string, items []any) bool {
	if len(items) > 0 {
		_, ok := items[0].(map[string]any)
		return ok
	}
	parsed, ok := openUISourceList(src, name)
	if !ok || len(parsed) == 0 {
		return false
	}
	_, ok = parsed[0].(map[string]any)
	return ok
}

// detectOpenUIListState finds the primary editable list variable and its
// current items. If the list has not been mutated yet in state, it parses the
// literal default array from src so existing items are never dropped.
func detectOpenUIListState(src string, state map[string]any) (varName string, items []any, ok bool) {
	mutated, ordered := openUIListNames(src)
	for _, name := range mutated {
		if arr, ok := openUIStateList(state, name); ok {
			return name, arr, true
		}
		if arr, ok := openUISourceList(src, name); ok {
			return name, arr, true
		}
	}
	for _, wantObject := range []bool{true, false} {
		for _, name := range ordered {
			arr, ok := openUIStateList(state, name)
			if ok && (!wantObject || openUIListLooksObject(src, name, arr)) {
				return name, arr, true
			}
		}
		seen := map[string]bool{}
		for _, name := range ordered {
			seen[name] = true
		}
		for _, k := range slices.Sorted(maps.Keys(state)) {
			name := strings.TrimPrefix(k, "$")
			if seen[name] {
				continue
			}
			arr, ok := openUIStateList(state, name)
			if !ok || (wantObject && !openUIListLooksObject(src, name, arr)) {
				continue
			}
			return name, arr, true
		}
	}
	for _, wantObject := range []bool{true, false} {
		for _, name := range ordered {
			arr, ok := openUISourceList(src, name)
			if ok && (!wantObject || openUIListLooksObject(src, name, arr)) {
				return name, arr, true
			}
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
				// Allocate IDs locally even if the model copied a sample ID.
				maxID++
				cloned["id"] = maxID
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

const taskActionID = "local-pin-task"

const taskProgram = `root = App("Tasks", [add, list])
$tasks = []
$title = ""
add = Form([Input("New task", $title, "What needs doing?", "text", {required: true})], "Add", @Action([@Set($tasks, @Append($tasks, {title: $title, done: false})), @Reset($title)]))
list = @Count($tasks) > 0 ? Card(@Each($tasks, "task", Row([Column([Checkbox(task.title, task.done, @Set($tasks, @Update($tasks, task.id, {done: !task.done})))]), Button("Delete", @Set($tasks, @Remove($tasks, task.id)), "ghost", "Delete this task?")], "between"))) : Empty("No tasks", "Select text and choose Add to Tasks.")`

func (p *Plugin) taskChoice() quickAction {
	q := quickAction{ID: taskActionID, DeskWidgetID: taskActionID, Label: "Pin as task", Icon: "pin"}
	for _, d := range p.desk {
		if d.Source == taskProgram && d.Folder == "" && d.DataFile == "" {
			q.Label = "Add to Tasks"
			q.DeskWidgetID = d.ID
			break
		}
	}
	return q
}

func (p *Plugin) pinTaskChecklist(text string) {
	if p.openDesk == nil || len(p.desk) >= maxDesktopWidgets {
		p.deskError("Can't pin Tasks", errors.New("make room on the desktop first"))
		return
	}
	w := store.Widget{ID: fmt.Sprintf("w-%d", time.Now().UnixNano()), Title: "Tasks", Format: "openui", Source: taskProgram, Bounds: p.nextDeskPlace(),
		State: encodeWidgetState(map[string]any{"$tasks": []any{map[string]any{"id": 1, "title": text, "done": false}}})}
	if err := p.openDeskWidget(w, true); err != nil {
		p.deskError("Couldn't pin Tasks", err)
		return
	}
	d := p.desk[len(p.desk)-1]
	if err := p.db.SaveWidget(w); err != nil {
		p.removeDeskWidget(d)
		p.deskError("Couldn't save Tasks", err)
		return
	}
	p.setDeskVisible(true)
	p.host.Toast(ui.Toast{Title: "Pinned Tasks", Type: native.ToastSuccess})
}

// A feed may change list data only. Program changes belong to explicit refinement.
func (p *Plugin) feedSelectionToWidget(widgetID string, sel proactive.SelectionContext) {
	text := strings.TrimSpace(sel.Text)
	if text == "" {
		return
	}
	if widgetID == taskActionID {
		widgetID = p.taskChoice().DeskWidgetID
		if widgetID == taskActionID {
			p.pinTaskChecklist(text)
			return
		}
	}
	idx := slices.IndexFunc(p.desk, func(d *deskWidget) bool { return d.ID == widgetID })
	if idx < 0 {
		return
	}
	d := p.desk[idx]
	if d.app == nil || d.DataFile != "" || d.Folder != "" {
		p.deskError("Can't add to "+d.Title, errors.New("choose an unbound list widget"))
		return
	}
	if d.Source == taskProgram {
		p.appendWidgetItems(d, "$tasks", nil, []any{map[string]any{"id": 1, "title": text, "done": false}})
		return
	}
	name, existing, ok := detectOpenUIListState(d.Source, d.app.State())
	if !ok {
		p.deskError("Can't add to "+d.Title, errors.New("no editable list found"))
		return
	}
	name = strings.TrimPrefix(name, "$")
	baseURL, key := p.setBaseURL.Get(), p.effectiveAPIKey()
	if key == "" && !llm.IsLocalURL(baseURL) {
		p.openPanelForSelection(sel, p.triggerPt)
		p.outputNeedsKey = true
		p.outputErr = llm.ErrMissingKey.Error()
		return
	}
	sample, _ := json.Marshal(existing[:min(2, len(existing))])
	prompt := fmt.Sprintf("Extract items for list %q. Match this sample: %s. Return JSON only: {\"var\":%q,\"append\":[...]}", name, sample, name)
	client, model, source := p.llmClient, p.setModel.Get(), d.Source
	p.host.Toast(ui.Toast{Title: "Adding to " + d.Title + "…", Type: native.ToastInfo})
	kernel.Go(d.host.scope, new(kernel.Task), func(ctx context.Context) ([]any, error) {
		raw, _, err := client.Stream(ctx, llm.Request{BaseURL: baseURL, APIKey: key, Model: model, MaxTokens: 512, Messages: []llm.Message{{Role: "system", Content: prompt}, {Role: "user", Content: text}}}, nil)
		if err != nil {
			return nil, err
		}
		target, items, valid := parseFeedAppend(raw)
		if !valid || target != name {
			return nil, errors.New("unexpected list response, widget left unchanged")
		}
		return items, nil
	}, func(items []any, err error) {
		if !slices.Contains(p.desk, d) || d.app == nil {
			return
		}
		if err != nil {
			p.deskError("Couldn't update "+d.Title, err)
			return
		}
		if source != d.Source || d.DataFile != "" || d.Folder != "" {
			p.deskError("Widget changed", errors.New("try adding the selection again"))
			return
		}
		p.appendWidgetItems(d, "$"+name, existing, items)
	})
}

func (p *Plugin) appendWidgetItems(d *deskWidget, key string, initial, items []any) {
	state := maps.Clone(d.app.State())
	if state == nil {
		state = make(map[string]any)
	}
	if current, ok := state[key].([]any); ok {
		initial = current
	}
	state[key] = appendToListState(initial, items)
	w := d.Widget
	w.State = encodeWidgetState(state)
	if err := p.db.SaveWidget(w); err != nil {
		p.deskError("Couldn't save "+d.Title, err)
		return
	}
	d.State = w.State
	d.stateDirty = false
	d.app = miniapp.New(d.host, state)
	d.app.SetProgram(d.Source, false)
	d.win.Invalidate()
	p.host.Toast(ui.Toast{Title: "Added to " + d.Title, Type: native.ToastSuccess})
}
