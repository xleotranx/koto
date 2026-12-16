package proactive

import (
	"context"
	"strings"
	"time"

	"koto/internal/agent"
	"koto/internal/contract/proactive"
	"koto/internal/detect"
	"koto/internal/llm"
	"koto/internal/magicink"

	"github.com/xleotranx/wada-kit/contract/shell"
	"github.com/xleotranx/wada-kit/kernel"
)

// resetSpotlightResult clears the previous outcome so a new one starts clean.
// It keeps spotApplied: the app still holds that text, and Undo must come
// before another Replace.
func (p *Plugin) resetSpotlightResult() {
	p.spotRunning = false
	p.spotOutput = ""
	p.spotErr = ""
	p.spotElapsedMs = 0
	p.spotShowDiff = false
	p.spotDiffSpans = nil
	p.spotCopied = false
	p.spotEditFailed = false
	p.spotHistory = nil
	p.spotHasCal = false
	p.spotCalSaved = false
	p.spotCalErr = ""
	p.spotCalTask = nil
	p.spotWebHTML = ""
	p.spotWidget = ""
	p.spotState = ""
	p.spotProposed = false
}

func (p *Plugin) cancelSpotlightRun() {
	if p.spotScope != nil {
		p.spotScope.Dispose()
		p.spotScope = nil
	}
	p.spotTask.Cancel()
	p.spotGen++
	p.spotRunning = false
}

func (p *Plugin) executeSpotlightSuggestion(s proactive.Suggestion) {
	if s.Kind == proactive.ActionOS && s.FilePath != "" {
		p.cancelSpotlightRun()
		p.openPath(&p.spotTask, s, func(err error) {
			if err == nil {
				p.hideSpotlight()
				return
			}
			p.resetSpotlightResult()
			p.spotStage = spotResult
			p.spotActionID = s.ActionID
			p.spotTitle = s.Title
			p.spotKind = s.Kind
			p.spotErr = err.Error()
		})
		return
	}
	if s.Kind == proactive.ActionLocal && s.RunLocal != nil {
		p.cancelSpotlightRun()
		p.resetSpotlightResult()
		res, err := s.RunLocal(context.Background(), p.spotSel)
		p.spotStage = spotResult
		p.spotActionID = s.ActionID
		p.spotTitle = s.Title
		p.spotKind = proactive.ActionLocal
		p.spotMode = proactive.OutputShow
		if s.Replaceable {
			p.spotMode = proactive.OutputReplace
		}
		if err != nil {
			p.spotErr = err.Error()
		} else {
			p.spotOutput = res
			p.spotDiffSpans = detect.WordDiff(p.spotSel.Text, res)
			p.recordHistory(proactive.Action{ID: s.ActionID, Name: s.Title, Kind: proactive.ActionLocal}, p.spotSel.AppName, p.spotSel.Text, res, "local", 0)
		}
		return
	}
	if act, ok := p.findAction(s.ActionID); ok {
		p.executeSpotlightAction(act, "")
	}
}

func (p *Plugin) executeSpotlightAction(act proactive.Action, adHocPrompt string) {
	text := strings.TrimSpace(p.spotSel.Text)
	if text == "" && adHocPrompt == "" {
		return
	}
	// With nothing selected, the query is the user's message to the agent.
	asking := text == ""
	if asking {
		text = adHocPrompt
		adHocPrompt = ""
		act = proactive.Action{ID: "proactive-agent", Name: "Ask Koto", Kind: proactive.ActionAgent, OutputMode: proactive.OutputShow, Prompt: askPrompt}
	}
	p.cancelSpotlightRun()
	p.spotScope = p.ctx.NewScope()
	scope := p.spotScope
	p.spotGen++
	gen := p.spotGen

	if adHocPrompt != "" {
		act = proactive.Action{
			ID:         "adhoc",
			Name:       adHocPrompt,
			Kind:       proactive.ActionAI,
			OutputMode: proactive.OutputReplace,
			Prompt:     adHocPrompt + "\n\nApply this directly to the user's text. Output the result cleanly.",
		}
	}

	p.resetSpotlightResult()
	p.spotStage = spotResult
	p.spotActionID = act.ID
	p.spotTitle = act.Name
	p.spotKind = act.Kind
	p.spotMode = act.OutputMode
	p.spotRunning = true
	if asking {
		p.spotHistory = BuildMessages(askPrompt, text, nil) // keeps follow-ups open
	}

	if adHocPrompt != "" || act.Kind == proactive.ActionAgent {
		if adHocPrompt != "" {
			act.ID = "proactive-agent"
			act.Name = adHocPrompt
			act.Kind = proactive.ActionAgent
			act.OutputMode = proactive.OutputReplace
		}
		p.spotKind = act.Kind
		p.runSpotlightAgent(scope, act, text, adHocPrompt)
		return
	}

	sysPrompt := BuildSystemPrompt(act, p.spotSel.AppName, time.Now().Format("2006-01-02"))
	msgs := BuildMessages(sysPrompt, text, nil)
	p.spotHistory = msgs

	model := act.ModelOverride
	if strings.TrimSpace(model) == "" {
		model = p.setModel.Get()
	}
	baseURL := p.setBaseURL.Get()
	apiKey := p.effectiveAPIKey()
	client := p.llmClient

	show := p.streamToSpotlight(scope, gen)
	kernel.Go(scope, &p.spotTask, func(ctx context.Context) (llmResult, error) {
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
		p.spotRunning = false
		if err != nil {
			p.spotErr = friendlyLLMError(err)
			return
		}
		p.spotOutput = res.Text
		p.spotElapsedMs = res.ElapsedMs
		p.spotHistory = append(p.spotHistory, llm.Message{Role: "assistant", Content: res.Text})
		p.spotDiffSpans = detect.WordDiff(text, res.Text)
		if act.Kind == proactive.ActionOS && act.PresetID == "calendar-event" {
			if draft, ok := ParseCalendarDraft(res.Text); ok {
				p.spotCalDraft = draft
				p.spotHasCal = true
			}
		}
		if act.Kind == proactive.ActionMagicInk {
			p.spotOutput = magicink.ExtractWidget(res.Text)
			p.renderSpotlightMagicInk(act.PresetID, p.spotOutput)
		}
		p.autoCopySpotlight()
		if act.ID != "adhoc" {
			_ = p.db.RecordUsage(act.ID)
			p.reloadActions()
		}
		p.recordHistory(act, p.spotSel.AppName, text, p.spotOutput, model, res.ElapsedMs)
	})
}

func (p *Plugin) streamToSpotlight(scope *kernel.Scope, gen uint64) func(string) {
	return streamTo(scope, func(text string) {
		if p.spotGen != gen || !p.spotRunning {
			return
		}
		p.spotOutput = text
	})
}

// runSpotlightAgent shows only the outcome, as runWorkbenchAgent does.
func (p *Plugin) runSpotlightAgent(scope *kernel.Scope, act proactive.Action, text, adHocPrompt string) {
	model := act.ModelOverride
	if strings.TrimSpace(model) == "" {
		model = p.setModel.Get()
	}
	baseURL := p.setBaseURL.Get()
	apiKey := p.effectiveAPIKey()
	providerID := p.setPreset.Get()
	runner := p.agentRunner
	appName := p.spotSel.AppName
	asking := strings.TrimSpace(p.spotSel.Text) == ""
	writable := p.spotSel.Writable && !asking
	instr := adHocPrompt
	if instr == "" {
		instr = act.Prompt
	}
	urls := append(p.allowedURLs(act, text), agent.ExtractURLs(adHocPrompt)...)
	sysPrompt := AgentSystemPrompt(appName, time.Now().Format("2006-01-02"), writable, instr)

	kernel.Go(scope, &p.spotTask, func(ctx context.Context) (agent.Outcome, error) {
		return runner.Run(ctx, agent.Request{
			BaseURL:      baseURL,
			APIKey:       apiKey,
			ProviderID:   providerID,
			Model:        model,
			SystemPrompt: sysPrompt,
			UserText:     text,
			AppName:      appName,
			Writable:     writable,
			Today:        time.Now().Format("2006-01-02"),
			EnableTools:  true,
			Files:        allowedFilePaths(text),
			URLs:         urls,
		})
	}, func(out agent.Outcome, err error) {
		p.spotRunning = false
		if err != nil {
			p.spotErr = friendlyLLMError(err)
			return
		}
		promoteWidget(&out, text)
		p.spotOutput = out.Text
		p.spotElapsedMs = out.ElapsedMs
		if out.Replacement != "" {
			p.spotOutput = out.Replacement
			p.spotProposed = true
		}
		if asking {
			p.spotHistory = append(p.spotHistory, llm.Message{Role: "assistant", Content: p.spotOutput})
		} else {
			p.spotDiffSpans = detect.WordDiff(text, p.spotOutput)
		}
		if out.Calendar != nil {
			p.spotCalDraft = *out.Calendar
			p.spotHasCal = true
		}
		if out.MagicInkRaw != "" {
			p.spotKind = proactive.ActionMagicInk
			p.spotHistory = nil // a plain follow-up can't redraw the agent's widget
			p.renderSpotlightMagicInk(out.MagicInkKind, out.MagicInkRaw)
		}
		p.autoCopySpotlight()
		if act.ID != "" && act.ID != "adhoc" {
			_ = p.db.RecordUsage(act.ID)
			p.reloadActions()
		}
		p.recordAgentHistory(act, appName, text, model, out)
	})
}

func (p *Plugin) runSpotlightFollowup(instruction string) {
	q := strings.TrimSpace(instruction)
	if q == "" || len(p.spotHistory) == 0 {
		return
	}
	p.cancelSpotlightRun()
	p.spotScope = p.ctx.NewScope()
	scope := p.spotScope
	p.spotGen++
	gen := p.spotGen

	p.spotFollowup = ""
	p.spotCopied = false
	p.spotRunning = true
	p.spotErr = ""
	p.spotHistory = append(p.spotHistory, llm.Message{Role: "user", Content: q})
	msgs := append([]llm.Message(nil), p.spotHistory...)

	act, _ := p.findAction(p.spotActionID)
	model := act.ModelOverride
	if strings.TrimSpace(model) == "" {
		model = p.setModel.Get()
	}
	baseURL := p.setBaseURL.Get()
	apiKey := p.effectiveAPIKey()
	client := p.llmClient
	origText := p.spotSel.Text
	kind := p.spotKind
	var web shell.WebView // the widget to refine
	if kind == proactive.ActionMagicInk && p.spotWebHTML != "" {
		web = p.spotWebView
	}

	show := p.streamToSpotlight(scope, gen)
	kernel.Go(scope, &p.spotTask, func(ctx context.Context) (llmResult, error) {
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
		p.spotRunning = false
		if err != nil {
			p.spotErr = friendlyLLMError(err)
			return
		}
		p.spotOutput = res.Text
		p.spotElapsedMs = res.ElapsedMs
		p.spotHistory = append(p.spotHistory, llm.Message{Role: "assistant", Content: res.Text})
		p.spotDiffSpans = detect.WordDiff(origText, res.Text)
		if kind == proactive.ActionMagicInk {
			p.spotOutput = magicink.ExtractWidget(res.Text)
			if res.WidgetState != "" {
				p.spotState = res.WidgetState
			}
			p.renderSpotlightMagicInk(act.PresetID, p.spotOutput)
		}
		p.autoCopySpotlight()
	})
}

func (p *Plugin) renderSpotlightMagicInk(presetID, raw string) {
	if presetID == "" {
		presetID = "magic-widget"
	}
	htmlDoc := magicink.RenderWidget(presetID, raw, p.isDark(), p.spotState)
	p.spotWebHTML = htmlDoc
	p.spotWidget = raw
	if p.spotWebView == nil {
		wv, err := p.host.NewWebView()
		if err != nil {
			return
		}
		p.spotWebView = wv
	}
	path, err := p.writeMagicInkFile("spotlight.html", htmlDoc)
	if err == nil {
		_ = p.spotWebView.LoadFile(path)
	}
}

// autoCopySpotlight copies the result of an action set to do so.
func (p *Plugin) autoCopySpotlight() {
	if p.spotMode == proactive.OutputCopy && p.spotOutput != "" {
		p.spotCopied = p.host.Copy(p.spotOutput) == nil
	}
}

// canReplace reports whether the result is text for the user's field. Next to a
// widget or an event it is only when the agent proposed it as such.
func (p *Plugin) canReplace() bool {
	isText := p.spotProposed || p.spotKind != proactive.ActionMagicInk && !p.spotHasCal
	return isText && p.spotSel.Writable && p.spotMode == proactive.OutputReplace && p.spotOutput != "" && p.spotErr == ""
}

func (p *Plugin) applySpotlightReplace(undo bool) bool {
	text := p.spotOutput
	if undo {
		text = p.spotApplied
	}
	if !p.spotSel.Writable || p.spotSel.TargetID == 0 || text == "" {
		return false
	}
	ok := p.bridge.ReplaceText(p.spotSel.TargetID, p.spotOriginal, text, undo)
	p.spotEditFailed = !ok
	if ok {
		p.spotApplied = text
		if undo {
			p.spotApplied = ""
		}
	}
	return ok
}
