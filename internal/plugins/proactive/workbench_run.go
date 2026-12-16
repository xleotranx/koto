package proactive

import (
	"context"
	"slices"
	"strings"
	"time"

	"koto/internal/agent"
	"koto/internal/contract/proactive"
	"koto/internal/detect"
	"koto/internal/llm"
	"koto/internal/magicink"
	"koto/internal/store"

	"github.com/xleotranx/wada-kit/contract/shell"
	"github.com/xleotranx/wada-kit/kernel"
	"github.com/xleotranx/wada-kit/native"

	"github.com/egoist/mygo/ui"
)

func (p *Plugin) runWorkbenchCurrent() {
	if p.spotStage != spotOff {
		if p.spotRunning {
			p.cancelSpotlightRun()
			p.spotStage = spotInput
			return
		}
		if p.spotStage == spotInput {
			p.submitSelection()
		}
		return
	}
	if p.running {
		p.cancelWorkbenchRun()
		return
	}
	if p.hasOutcome() && !p.viewSource {
		if act, ok := p.findAction(p.selectedAction); ok {
			p.runWorkbenchAction(act)
		}
		return
	}
	if !p.expanded {
		if p.mode == ghost && strings.TrimSpace(p.instruction) != "" {
			p.ask()
			return
		}
		p.refreshWorkbenchSuggestions()
		if actions := p.quickActions(); len(actions) > 0 {
			actions[0].run()
			return
		}
	}
	if act, ok := p.findAction(p.selectedAction); ok {
		p.runWorkbenchAction(act)
	}
}

func (p *Plugin) runProposedAction(pa proactive.ProposedAction) {
	p.runWorkbenchAction(proposedAction(pa))
}

func proposedAction(pa proactive.ProposedAction) proactive.Action {
	act := proactive.Action{
		ID:         "proposed-" + strings.ToLower(strings.ReplaceAll(pa.Title, " ", "-")),
		PresetID:   "magic-widget",
		Name:       pa.Title,
		Kind:       pa.Kind,
		OutputMode: pa.OutputMode,
		Prompt:     pa.Prompt,
	}
	if pa.Kind == proactive.ActionOS {
		act.PresetID = "calendar-event"
	}
	return act
}

func (p *Plugin) runWorkbenchSuggestion(s proactive.Suggestion) {
	if s.Kind == proactive.ActionOS && s.FilePath != "" {
		p.openPath(&p.openTask, s, func(err error) {
			if err != nil {
				p.host.Toast(ui.Toast{Title: "Couldn't open path", Description: err.Error(), Type: native.ToastError})
			}
		})
		return
	}
	if s.Kind == proactive.ActionLocal && s.RunLocal != nil {
		p.cancelWorkbenchRun()
		p.resetWorkbenchOutcome()
		p.selectedAction = s.ActionID
		p.activeTitle = s.Title
		p.activeKind = proactive.ActionLocal
		res, err := s.RunLocal(context.Background(), proactive.SelectionContext{Text: p.inputText, Source: "canvas"})
		if err != nil {
			p.outputErr = err.Error()
			return
		}
		p.outputText = res
		p.diffSpans = detect.WordDiff(p.inputText, res)
		p.recordHistory(proactive.Action{ID: s.ActionID, Name: s.Title, Kind: proactive.ActionLocal}, "Canvas", p.inputText, res, "local", 0)
		return
	}
	if act, ok := p.findAction(s.ActionID); ok {
		p.runWorkbenchAction(act)
	}
}

func (p *Plugin) cancelWorkbenchRun() {
	if p.runScope != nil {
		p.runScope.Dispose()
		p.runScope = nil
	}
	p.runTask.Cancel()
	p.runGen++
	p.running = false
}

// resetWorkbenchOutcome clears the previous result so a new one starts clean.
func (p *Plugin) resetWorkbenchOutcome() {
	p.viewSource = false
	p.running = false
	p.outputText = ""
	p.outputErr = ""
	p.elapsedMs = 0
	p.showDiff = false
	p.diffSpans = nil
	p.hasCalendar = false
	p.calendarSaved = false
	p.calendarErr = ""
	p.calTask = nil
	p.wbWebViewHTML = ""
	p.wbWidget = ""
	p.wbState = ""
	p.deskTarget = ""
	p.conversation = nil
	p.followupDraft = ""
}

func (p *Plugin) runWorkbenchAction(act proactive.Action) {
	text := strings.TrimSpace(p.inputText)
	if text == "" {
		p.outputErr = "Paste text or try an example first."
		return
	}
	p.cancelWorkbenchRun()
	p.runScope = p.ctx.NewScope()
	scope := p.runScope
	p.runGen++
	gen := p.runGen

	p.resetWorkbenchOutcome()
	p.selectedAction = act.ID
	p.activeTitle = act.Name
	p.activeKind = act.Kind
	p.running = true

	if act.Kind == proactive.ActionAgent {
		p.runWorkbenchAgent(scope, act, text)
		return
	}

	sysPrompt := BuildSystemPrompt(act, "Koto", time.Now().Format("2006-01-02"))
	msgs := BuildMessages(sysPrompt, text, nil)
	p.conversation = msgs

	model := act.ModelOverride
	if strings.TrimSpace(model) == "" {
		model = p.setModel.Get()
	}
	baseURL := p.setBaseURL.Get()
	apiKey := p.effectiveAPIKey()
	client := p.llmClient

	show := streamTo(scope, func(text string) {
		if p.runGen == gen && p.running {
			p.outputText = text
		}
	})
	kernel.Go(scope, &p.runTask, func(ctx context.Context) (llmResult, error) {
		var acc strings.Builder
		full, ms, err := client.Stream(ctx, BuildLLMReq(baseURL, apiKey, model, msgs), func(delta string) {
			if act.Kind == proactive.ActionMagicInk {
				return // only the finished widget is worth showing
			}
			acc.WriteString(delta)
			show(acc.String())
		})
		return llmResult{Text: full, ElapsedMs: ms}, err
	}, func(res llmResult, err error) {
		p.running = false
		if err != nil {
			p.outputErr = friendlyLLMError(err)
			return
		}
		p.outputText = res.Text
		p.elapsedMs = res.ElapsedMs
		p.conversation = append(p.conversation, llm.Message{Role: "assistant", Content: res.Text})
		p.diffSpans = detect.WordDiff(text, res.Text)
		if act.Kind == proactive.ActionOS && act.PresetID == "calendar-event" {
			if draft, ok := ParseCalendarDraft(res.Text); ok {
				p.calendarDraft = draft
				p.hasCalendar = true
			}
		}
		if act.Kind == proactive.ActionMagicInk {
			p.outputText = magicink.ExtractWidget(res.Text)
			p.renderWorkbenchMagicInk(act.PresetID, p.outputText, "")
		}
		p.autoCopyWorkbench(act)
		_ = p.db.RecordUsage(act.ID)
		p.reloadActions()
		p.recordHistory(act, "Koto", text, p.outputText, model, res.ElapsedMs)
	})
}

// runWorkbenchAgent shows only the outcome: what the agent says between its
// tool calls is no result.
func (p *Plugin) runWorkbenchAgent(scope *kernel.Scope, act proactive.Action, text string) {
	model := act.ModelOverride
	if strings.TrimSpace(model) == "" {
		model = p.setModel.Get()
	}
	baseURL := p.setBaseURL.Get()
	apiKey := p.effectiveAPIKey()
	providerID := p.setPreset.Get()
	runner := p.agentRunner
	urls := p.allowedURLs(act, text)
	sysPrompt := AgentSystemPrompt("Koto", time.Now().Format("2006-01-02"), false, act.Prompt)

	kernel.Go(scope, &p.runTask, func(ctx context.Context) (agent.Outcome, error) {
		return runner.Run(ctx, agent.Request{
			BaseURL:      baseURL,
			APIKey:       apiKey,
			ProviderID:   providerID,
			Model:        model,
			SystemPrompt: sysPrompt,
			UserText:     text,
			AppName:      "Koto",
			Writable:     false,
			Today:        time.Now().Format("2006-01-02"),
			EnableTools:  true,
			Files:        allowedFilePaths(text),
			URLs:         urls,
		})
	}, func(out agent.Outcome, err error) {
		p.running = false
		if err != nil {
			p.outputErr = friendlyLLMError(err)
			return
		}
		promoteWidget(&out, text)
		p.outputText = out.Text
		p.elapsedMs = out.ElapsedMs
		if out.Replacement != "" {
			p.outputText = out.Replacement
			p.diffSpans = detect.WordDiff(text, out.Replacement)
		} else {
			p.diffSpans = detect.WordDiff(text, out.Text)
		}
		if out.Calendar != nil {
			p.calendarDraft = *out.Calendar
			p.hasCalendar = true
		}
		if out.MagicInkRaw != "" {
			p.activeKind = proactive.ActionMagicInk
			p.renderWorkbenchMagicInk(out.MagicInkKind, out.MagicInkRaw, "")
		}
		p.autoCopyWorkbench(act)
		_ = p.db.RecordUsage(act.ID)
		p.reloadActions()
		p.recordAgentHistory(act, "Koto", text, model, out)
	})
}

func (p *Plugin) runWorkbenchFollowup(instruction string) {
	q := strings.TrimSpace(instruction)
	if q == "" || len(p.conversation) == 0 {
		return
	}
	p.cancelWorkbenchRun()
	p.runScope = p.ctx.NewScope()
	scope := p.runScope
	p.runGen++
	gen := p.runGen

	p.followupDraft = ""
	p.running = true
	p.outputErr = ""
	p.conversation = append(p.conversation, llm.Message{Role: "user", Content: q})
	msgs := append([]llm.Message(nil), p.conversation...)

	act, _ := p.findAction(p.selectedAction)
	kind := p.activeKind
	if kind == "" {
		kind = act.Kind
	}
	model := act.ModelOverride
	if strings.TrimSpace(model) == "" {
		model = p.setModel.Get()
	}
	baseURL := p.setBaseURL.Get()
	apiKey := p.effectiveAPIKey()
	client := p.llmClient
	origInput := p.inputText
	var web shell.WebView // the widget to refine
	if kind == proactive.ActionMagicInk && p.wbWebViewHTML != "" {
		web = p.wbWebView
	}

	show := streamTo(scope, func(text string) {
		if p.runGen == gen && p.running {
			p.outputText = text
		}
	})
	kernel.Go(scope, &p.runTask, func(ctx context.Context) (llmResult, error) {
		var acc strings.Builder
		full, ms, err := client.Stream(ctx, BuildLLMReq(baseURL, apiKey, model, msgs), func(delta string) {
			if kind == proactive.ActionMagicInk {
				return // only the finished widget is worth showing
			}
			acc.WriteString(delta)
			show(acc.String())
		})
		res := llmResult{Text: full, ElapsedMs: ms}
		if err == nil && web != nil {
			res.WidgetState = readWidgetState(ctx, web)
		}
		return res, err
	}, func(res llmResult, err error) {
		p.running = false
		if err != nil {
			p.outputErr = friendlyLLMError(err)
			return
		}
		p.outputText = res.Text
		p.elapsedMs = res.ElapsedMs
		p.conversation = append(p.conversation, llm.Message{Role: "assistant", Content: res.Text})
		p.diffSpans = detect.WordDiff(origInput, res.Text)
		if kind == proactive.ActionMagicInk {
			presetID := act.PresetID
			if presetID == "" {
				presetID = "magic-widget"
			}
			p.outputText = magicink.ExtractWidget(res.Text)
			if res.WidgetState != "" {
				p.wbState = res.WidgetState
			}
			state := p.wbState
			if i := slices.IndexFunc(p.desk, func(d *deskWidget) bool { return d.ID == p.deskTarget }); i >= 0 && state == "" {
				state = p.desk[i].State
			}
			p.renderWorkbenchMagicInk(presetID, p.outputText, state)
		}
		p.autoCopyWorkbench(act)
	})
}

// promoteWidget makes a widget the agent wrote into its reply, instead of
// passing it to render_magic_ink, the widget of the run. When the user's own
// text is markup, the reply is more likely an edit of it. The reply stays whole:
// it may be an answer with the markup only as an example.
func promoteWidget(out *agent.Outcome, input string) {
	if out.MagicInkRaw != "" || out.Replacement != "" || strings.Contains(input, "</") {
		return
	}
	if w, ok := magicink.FindWidget(out.Text); ok {
		out.MagicInkKind, out.MagicInkRaw = "magic-widget", w
	}
}

// autoCopyWorkbench copies the result of an action set to do so.
func (p *Plugin) autoCopyWorkbench(act proactive.Action) {
	if act.OutputMode != proactive.OutputCopy || p.outputText == "" {
		return
	}
	if err := p.host.Copy(p.outputText); err != nil {
		p.host.Toast(ui.Toast{Title: "Couldn't copy the result", Description: err.Error(), Type: native.ToastError})
		return
	}
	p.host.Toast(ui.Toast{Title: "Copied to clipboard", Description: act.Name, Type: native.ToastSuccess})
}

func (p *Plugin) renderWorkbenchMagicInk(presetID, raw, state string) {
	dark := p.isDark()
	htmlDoc := magicink.RenderWidget(presetID, raw, dark, state)
	p.wbWebViewHTML = htmlDoc
	p.wbWidget = raw
	if p.wbWebView == nil {
		wv, err := p.host.NewWebView()
		if err != nil {
			return
		}
		p.wbWebView = wv
	}
	path, err := p.writeMagicInkFile("workbench.html", htmlDoc)
	if err == nil {
		_ = p.wbWebView.LoadFile(path)
	}
}

func (p *Plugin) recordHistory(act proactive.Action, appName, input, output, model string, ms int) {
	_ = p.db.AddHistory(store.HistoryEntry{
		ActionID:   act.ID,
		ActionName: act.Name,
		Kind:       act.Kind,
		SourceApp:  appName,
		InputText:  input,
		OutputText: output,
		Model:      model,
		ElapsedMs:  ms,
	})
	p.reloadHistory()
}

// recordAgentHistory records what the agent made: a widget, with the reply when
// the widget came out of it, and a rewrite, which gets an entry of its own.
func (p *Plugin) recordAgentHistory(act proactive.Action, appName, input, model string, out agent.Outcome) {
	if out.MagicInkRaw == "" {
		output := out.Text
		if out.Replacement != "" {
			output = out.Replacement
		}
		p.recordHistory(act, appName, input, output, model, out.ElapsedMs)
		return
	}
	if out.Replacement != "" {
		p.recordHistory(act, appName, input, out.Replacement, model, out.ElapsedMs)
	}
	output := out.MagicInkRaw
	if strings.Contains(out.Text, output) {
		output = out.Text
	}
	act.Kind = proactive.ActionMagicInk
	p.recordHistory(act, appName, input, output, model, out.ElapsedMs)
}
