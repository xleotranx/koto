package proactive

import (
	"context"
	"fmt"
	"math"
	"slices"
	"strings"
	"time"

	"koto/internal/agent"
	"koto/internal/contract/proactive"
	"koto/internal/detect"
	"koto/internal/llm"
	"koto/internal/magicink"
	"koto/internal/platform"

	kitsettings "github.com/xleotranx/wada-kit/contract/settings"
	"github.com/xleotranx/wada-kit/kernel"
	"github.com/xleotranx/wada-kit/native"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
)

const (
	triggerHeight   = 34
	triggerGap      = 14  // from the pointer, to clear the line it is on
	triggerMaxLabel = 180 // longer action names end in an ellipsis
)

// BuildLLMReq constructs a streaming llm.Request cleanly.
func BuildLLMReq(baseURL, apiKey, model string, msgs []llm.Message) llm.Request {
	return llm.Request{
		BaseURL:  baseURL,
		APIKey:   apiKey,
		Model:    model,
		Messages: msgs,
	}
}

func (p *Plugin) initNativeSurfaces() {
	if p.panel != nil {
		p.ctx.OnDispose(p.panel.OnHide(p.endSelection))
	}
	p.trigWidth = 160 // until the first frame measures the label
	p.trigWin = mygo.NewWindow(mygo.WindowOptions{
		Title:             "Koto Trigger",
		Width:             p.trigWidth,
		Height:            triggerHeight,
		Panel:             true,
		Frameless:         true,
		Transparent:       true,
		Hidden:            true,
		AlwaysOnTop:       true,
		DisableResize:     true,
		DisableMinimize:   true,
		DisableMaximize:   true,
		DisableFullScreen: true,
		CornerRadius:      17,
		Vibrancy:          mygo.VibrancyGlass,
		Content:           ui.View(p.triggerView),
	})

	p.initTray()

	p.bridge.SetMouseMonitorEnabled(p.setTrigger.Get())
	p.bridge.StartMouseMonitor(func(pt platform.Point, upward bool, raw platform.CapturedSelection) {
		p.ctx.Post(func() {
			p.onMouseSelection(pt, upward, proactive.SelectionContext{
				Text:     raw.Text,
				AppName:  raw.AppName,
				BundleID: raw.BundleID,
				Writable: raw.Writable,
				TargetID: raw.TargetID,
				Source:   "selection",
			})
		})
	}, func() {
		p.ctx.Post(p.dismissUnpinnedOverlays)
	})
}

func (p *Plugin) initTray() {
	trigOn := p.setTrigger.Get()
	items := []*mygo.MenuItem{
		{
			Label: "Open Koto Actions",
			Click: func(*mygo.MenuItem, *mygo.Window) {
				p.ctx.Post(func() {
					p.showTab(tabRun)
				})
			},
		},
		{
			Label: "Spotlight…",
			Click: func(*mygo.MenuItem, *mygo.Window) {
				p.ctx.Post(p.triggerGlobalSpotlight)
			},
		},
	}
	if p.bridge.SupportsNative() {
		items = append(items, &mygo.MenuItem{
			Label: "Scan Screen (OCR)…",
			Click: func(*mygo.MenuItem, *mygo.Window) {
				p.ctx.Post(func() { p.startScreenOCR(true) })
			},
		})
	}
	items = append(items,
		&mygo.MenuItem{Type: mygo.MenuItemSeparator},
		&mygo.MenuItem{
			Label:   "Floating Trigger",
			Type:    mygo.MenuItemCheckbox,
			Checked: trigOn,
			Click: func(*mygo.MenuItem, *mygo.Window) {
				p.ctx.Post(func() {
					next := !p.setTrigger.Get()
					_ = p.setTrigger.Set(next)
					p.bridge.SetMouseMonitorEnabled(next)
					if !next {
						p.hideTrigger()
					}
				})
			},
		},
		&mygo.MenuItem{
			Label: "Settings…",
			Click: func(*mygo.MenuItem, *mygo.Window) {
				p.ctx.Post(func() {
					p.endSelection()
					p.host.SetHidden(false)
					p.host.ShowPage(kitsettings.PageID)
				})
			},
		},
		&mygo.MenuItem{Type: mygo.MenuItemSeparator},
		&mygo.MenuItem{
			Label: "Quit Koto",
			Click: func(*mygo.MenuItem, *mygo.Window) { mygo.App.Quit() },
		},
	)
	tray, err := mygo.NewTray(mygo.TrayOptions{
		ID:             "koto-tray",
		Icon:           trayIcon,
		IconIsTemplate: true,
		ToolTip:        "Koto — Proactive Actions",
		Menu:           mygo.NewMenu(items),
	})
	if err == nil {
		p.tray = tray
	}
}

func (p *Plugin) onMouseSelection(pt platform.Point, upward bool, sel proactive.SelectionContext) {
	if !p.setTrigger.Get() || strings.TrimSpace(sel.Text) == "" {
		p.bridge.ReleaseTarget(sel.TargetID)
		return
	}
	if p.spotStage != spotOff {
		p.bridge.ReleaseTarget(sel.TargetID)
		return
	}
	p.bridge.ReleaseTarget(p.trigSel.TargetID)
	p.trigSel = sel
	p.trigAnchor, p.trigUpward = pt, upward
	p.showTrigger()
}

func (p *Plugin) showTrigger() {
	if p.trigWin == nil {
		return
	}
	p.placeTrigger()
	p.trigWin.ShowInactive()
	p.trigWin.Invalidate()
	p.bridge.SetOverlayVisible(true)
}

// triggerOrigin puts the pill on the side of the pointer away from the
// selection: above it after an upward drag, else below.
func triggerOrigin(pt platform.Point, upward bool) (x, y int) {
	if upward {
		return pt.X, pt.Y - triggerGap - triggerHeight
	}
	return pt.X + 10, pt.Y + triggerGap
}

func (p *Plugin) placeTrigger() {
	x, y := triggerOrigin(p.trigAnchor, p.trigUpward)
	x, y = clampToDisplay(x, y, p.trigWidth, triggerHeight)
	p.trigWin.SetBounds(mygo.Rectangle{X: x, Y: y, Width: p.trigWidth, Height: triggerHeight})
}

// fitTrigger resizes the pill when its label needs another width.
func (p *Plugin) fitTrigger(width int) {
	if width == p.trigWidth {
		return
	}
	p.trigWidth = width
	if p.trigWin != nil {
		p.ctx.Post(p.placeTrigger)
	}
}

func (p *Plugin) hideTrigger() {
	if p.trigWin != nil && p.trigWin.IsVisible() {
		p.trigWin.Hide()
	}
	p.bridge.ReleaseTarget(p.trigSel.TargetID)
	p.trigSel = proactive.SelectionContext{}
	p.syncOverlayFlag()
}

func (p *Plugin) syncOverlayFlag() {
	vis := (p.trigWin != nil && p.trigWin.IsVisible()) ||
		(p.spotStage != spotOff && !p.spotPinned)
	p.bridge.SetOverlayVisible(vis)
}

func (p *Plugin) dismissUnpinnedOverlays() {
	if p.trigWin != nil && p.trigWin.IsVisible() {
		p.hideTrigger()
	}
	if p.spotStage != spotOff && !p.spotPinned {
		p.hideSpotlight()
	}
}

func (p *Plugin) triggerGlobalSpotlight() {
	p.hideTrigger()
	raw := p.bridge.CaptureSelection(true)
	sel := proactive.SelectionContext{
		Text:     raw.Text,
		AppName:  raw.AppName,
		BundleID: raw.BundleID,
		Writable: raw.Writable,
		TargetID: raw.TargetID,
		Source:   "selection",
	}
	pt := p.bridge.CursorPos()
	p.openSpotlightWithSelection(sel, pt)
}

func (p *Plugin) triggerInAppSpotlight() {
	if p.spotStage != spotOff {
		if !p.spotRunning {
			p.spotStage = spotInput
			p.expanded = true
			p.spotFocus = true
		}
		return
	}
	text := strings.TrimSpace(p.inputText)
	if text == "" {
		text = strings.TrimSpace(p.outputText)
	}
	pt := p.bridge.CursorPos()
	p.openSpotlightWithSelection(proactive.SelectionContext{
		Text:    text,
		AppName: "Koto",
		Source:  "canvas",
	}, pt)
}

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
	p.spotSteps = nil
}

func (p *Plugin) openSpotlightWithSelection(sel proactive.SelectionContext, anchor platform.Point) {
	p.cancelSpotlightRun()
	p.bridge.ReleaseTarget(p.spotSel.TargetID)

	p.spotSel = sel
	if p.spotStage == spotOff {
		p.savedMode, p.savedExpanded = p.mode, p.expanded
	}
	p.mode, p.expanded = ghost, false
	p.spotOriginal = sel.Text
	p.spotFocus = true
	p.spotStage = spotInput
	p.spotQuery = ""
	p.spotHighlight = 0
	p.spotActionID = ""
	p.spotTitle = ""
	p.spotKind = ""
	p.spotApplied = ""
	p.spotPinned = false
	p.spotFollowup = ""
	p.resetSpotlightResult()
	p.selectionChanged()
	p.activeTab = tabRun
	p.host.ShowPage(workbenchPageID)
	if p.panel != nil && sel.Source != "canvas" {
		width, height := p.panel.Size()
		x, y := clampToDisplay(anchor.X-width/2, anchor.Y+18, width, height)
		p.panel.SetPosition(x, y)
	}
	p.host.SetHidden(false)
	p.syncOverlayFlag()
}

// endSelection releases only the temporary capture. The canvas and any
// unfinished draft remain available when the panel is next shown.
func (p *Plugin) endSelection() {
	if p.spotStage == spotOff {
		return
	}
	p.cancelSpotlightRun()
	p.bridge.ReleaseTarget(p.spotSel.TargetID)
	p.spotSel = proactive.SelectionContext{}
	p.spotStage = spotOff
	p.spotOriginal, p.spotApplied, p.spotQuery = "", "", ""
	p.spotTitle, p.spotFollowup = "", ""
	p.spotScroll = false
	p.spotSuggestions = nil
	p.clearSelectionProposals()
	p.resetSpotlightResult()
	p.mode, p.expanded = p.savedMode, p.savedExpanded
	p.syncOverlayFlag()
}

func (p *Plugin) hideSpotlight() {
	p.endSelection()
	p.host.SetHidden(true)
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
		p.runSpotlightAgent(scope, gen, act, text, adHocPrompt)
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
			p.renderSpotlightMagicInk(act.PresetID, res.Text)
		}
		p.autoCopySpotlight()
		if act.ID != "adhoc" {
			_ = p.db.RecordUsage(act.ID)
			p.reloadActions()
		}
		p.recordHistory(act, p.spotSel.AppName, text, res.Text, model, res.ElapsedMs)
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

func (p *Plugin) runSpotlightAgent(scope *kernel.Scope, gen uint64, act proactive.Action, text, adHocPrompt string) {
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

	show := p.streamToSpotlight(scope, gen)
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
		}, agent.Callbacks{
			OnDelta: show,
			OnSteps: func(steps []agent.ToolStep) {
				scope.Post(func() {
					if p.spotGen == gen {
						p.spotSteps = steps
					}
				})
			},
		})
	}, func(out agent.Outcome, err error) {
		p.spotRunning = false
		if err != nil {
			p.spotErr = friendlyLLMError(err)
			return
		}
		p.spotSteps = out.Steps
		p.spotOutput = out.Text
		p.spotElapsedMs = out.ElapsedMs
		if out.Replacement != "" {
			p.spotOutput = out.Replacement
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
		p.recordHistory(act, appName, text, p.spotOutput, model, out.ElapsedMs)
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

	show := p.streamToSpotlight(scope, gen)
	kernel.Go(scope, &p.spotTask, func(ctx context.Context) (llmResult, error) {
		var acc strings.Builder
		full, ms, err := client.Stream(ctx, BuildLLMReq(baseURL, apiKey, model, msgs), func(delta string) {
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
		p.spotDiffSpans = detect.WordDiff(origText, res.Text)
		if p.spotKind == proactive.ActionMagicInk {
			p.renderSpotlightMagicInk(act.PresetID, res.Text)
		}
		p.autoCopySpotlight()
	})
}

func (p *Plugin) renderSpotlightMagicInk(presetID, raw string) {
	if presetID == "" {
		presetID = "magic-widget"
	}
	htmlDoc := magicink.RenderWidget(presetID, raw, p.isDark())
	p.spotWebHTML = htmlDoc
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

func (p *Plugin) confirmSpotlightCalendar() {
	if !p.spotHasCal || p.spotCalSaved || p.spotCalTask != nil && p.spotCalTask.Running() {
		return
	}
	d := p.spotCalDraft
	p.spotCalErr = ""
	task := &kernel.Task{}
	p.spotCalTask = task
	p.saveCalendarEvent(task, d, func(err error) {
		p.finishCalendarSave(task, d, err)
	})
}

func (p *Plugin) applyFloatingTheme(c *ui.Context) native.Palette {
	c.SetTheme(native.Theme(p.isDark()))
	return native.PaletteFor(c)
}

func (p *Plugin) triggerView(c *ui.Context) {
	pal := p.applyFloatingTheme(c)
	quickID := p.setQuickAct.Get()
	quickName := "Action"
	if act, ok := p.findAction(quickID); ok {
		quickName = act.Name
	}

	const pad, btnPad, icon, gap = 4, 9, 14, 5
	nameW, _ := c.MeasureText(0, ui.Span{Text: quickName, Size: 12, Weight: 500})
	labelW := min(math.Ceil(float64(nameW))+1, triggerMaxLabel)
	askBtnW := 26.0
	quickBtnW := labelW + icon + gap + 2*btnPad
	p.fitTrigger(int(quickBtnW + askBtnW + 2*pad + 2 + 1 + 2*2)) // border, divider, two gaps

	root := ui.Row(c).Fill().Padding(4, pad).Gap(2).AlignItems(ui.Center).
		Background(pal.PanelBg).Border(1, pal.Hairline).Radius(17)
	root.Children(func() {
		c.Key("trig:quick")
		qBtn := ui.ButtonBase(c).Label(quickName).Width(float32(quickBtnW)).Shrink(0).Height(26).Radius(13).
			Center().Cursor(ui.CursorPointer)
		if qBtn.Hovered() {
			qBtn.Background(pal.Hover)
		}
		qBtn.OnClick(func() {
			sel := p.trigSel
			pt := p.trigAnchor
			p.trigSel = proactive.SelectionContext{}
			if p.trigWin != nil {
				p.trigWin.Hide()
			}
			p.openSpotlightWithSelection(sel, pt)
			if act, ok := p.findAction(quickID); ok {
				p.executeSpotlightAction(act, "")
			}
		})
		qBtn.Children(func() {
			ui.Row(c).Gap(gap).AlignItems(ui.Center).Children(func() {
				ui.Icon(c, iconKoto()).Width(icon).Height(icon).Shrink(0).TextColor(pal.Orange)
				ui.Text(c, quickName).FontSize(12).FontWeight(500).TextColor(pal.Text).Width(float32(labelW)).SingleLine()
			})
		})

		ui.Box(c).Width(1).Height(14).Shrink(0).Background(pal.Hairline)

		c.Key("trig:ask")
		aBtn := ui.ButtonBase(c).Label("Ask").Tooltip("Ask Koto").Width(float32(askBtnW)).Shrink(0).Height(26).Radius(13).
			Center().Cursor(ui.CursorPointer)
		if aBtn.Hovered() {
			aBtn.Background(pal.Hover)
		}
		aBtn.OnClick(func() {
			sel := p.trigSel
			pt := p.trigAnchor
			p.trigSel = proactive.SelectionContext{}
			if p.trigWin != nil {
				p.trigWin.Hide()
			}
			p.openSpotlightWithSelection(sel, pt)
		})
		aBtn.Children(func() {
			ui.Icon(c, iconSparkles()).Width(14).Height(14).TextColor(pal.Muted)
		})
	})
}

type spotlightRow struct {
	isSuggestion bool
	suggestion   proactive.Suggestion
	action       proactive.Action
	isAdHoc      bool
}

func (p *Plugin) spotlightList(c *ui.Context, pal native.Palette) {
	q := strings.TrimSpace(p.spotQuery)
	rows := p.buildSpotlightRows(q)
	if p.expanded && q == "" {
		ui.Row(c).Padding(0, 14).Gap(8).AlignItems(ui.Center).Children(func() {
			label := "Propose smart actions"
			if p.spotTriage.Running() {
				label = "Thinking…"
			}
			propose := iconButton(c, pal, label, iconSparkles(), native.ButtonSecondary, p.proposeSelectionActions)
			propose.Disabled(p.spotTriage.Running() || strings.TrimSpace(p.spotSel.Text) == "")
			if p.spotTriageErr != "" {
				ui.Text(c, p.spotTriageErr).Width(0).Grow(1).FontSize(12).TextColor(pal.Danger)
			}
		})
	}
	ui.Scroll(c.Key("spot:list")).FillWidth().Height(234).Padding(8, 10).Children(func() {
		ui.Column(c).FillWidth().Gap(4).Children(func() {
			for i, r := range rows {
				c.Key(fmt.Sprintf("srow:%d", i))
				selected := i == p.spotHighlight
				rCopy := r
				btn := ui.ButtonBase(c).Label("Spotlight item").FillWidth().Padding(8, 10).Radius(8).Cursor(ui.CursorPointer)
				if selected {
					if p.spotScroll {
						btn.ScrollIntoView()
						p.spotScroll = false
					}
					btn.Background(pal.Selected)
				} else if btn.Hovered() {
					btn.Background(pal.Hover)
				}
				btn.OnClick(func() { p.triggerSpotlightRow(rCopy, q) })
				btn.Children(func() {
					ui.Row(c).FillWidth().Gap(10).AlignItems(ui.Center).Children(func() {
						switch {
						case rCopy.isAdHoc:
							ui.Icon(c, iconWand()).Width(15).Height(15).TextColor(pal.Orange)
							ui.Text(c, fmt.Sprintf("Run %q", q)).FontSize(13).FontWeight(500).TextColor(pal.Text).Width(0).Grow(1).SingleLine()
							ui.Text(c, "↵").FontSize(12).TextColor(pal.Muted)
						case rCopy.isSuggestion:
							ui.Icon(c, iconZap()).Width(15).Height(15).TextColor(pal.GreenBadge)
							ui.Column(c).Width(0).Grow(1).Gap(1).Children(func() {
								ui.Text(c, rCopy.suggestion.Title).FontSize(13).FontWeight(500).TextColor(pal.Text).SingleLine()
								ui.Text(c, rCopy.suggestion.Subtitle).FontSize(11).TextColor(pal.Muted).SingleLine()
							})
							ui.Text(c, rCopy.suggestion.Badge).FontSize(11).FontWeight(600).TextColor(pal.GreenBadge)
						default:
							ui.Icon(c, actionIcon(rCopy.action.Icon)).Width(15).Height(15).TextColor(pal.Orange)
							ui.Column(c).Width(0).Grow(1).Gap(1).Children(func() {
								ui.Text(c, rCopy.action.Name).FontSize(13).FontWeight(500).TextColor(pal.Text).SingleLine()
								if rCopy.action.Description != "" {
									ui.Text(c, rCopy.action.Description).FontSize(11).TextColor(pal.Muted).SingleLine()
								}
							})
						}
					})
				})
			}
		})
	})
}

// boostedIn reports whether a is to come first in the app sel is from.
func boostedIn(a proactive.Action, sel proactive.SelectionContext) bool {
	app := strings.ToLower(sel.AppName + "\n" + sel.BundleID)
	return slices.ContainsFunc(a.AppBoost, func(hint string) bool {
		hint = strings.ToLower(strings.TrimSpace(hint))
		return hint != "" && strings.Contains(app, hint)
	})
}

func (p *Plugin) buildSpotlightRows(q string) []spotlightRow {
	var rows []spotlightRow
	if q != "" {
		rows = append(rows, spotlightRow{isAdHoc: true})
	} else {
		for _, act := range p.spotProposals {
			rows = append(rows, spotlightRow{action: act})
		}
		for _, s := range p.spotSuggestions {
			rows = append(rows, spotlightRow{isSuggestion: true, suggestion: s})
		}
	}
	low := strings.ToLower(q)
	rank := func(a proactive.Action) int {
		switch {
		case boostedIn(a, p.spotSel):
			return 0
		case a.Pinned:
			return 1
		default:
			return 2
		}
	}
	for r := range 3 {
		for _, a := range p.actions {
			if rank(a) != r {
				continue
			}
			if low != "" && !strings.Contains(strings.ToLower(a.Name+" "+a.Description+" "+a.Category), low) {
				continue
			}
			rows = append(rows, spotlightRow{action: a})
		}
	}
	return rows
}

func (p *Plugin) triggerSpotlightRow(r spotlightRow, q string) {
	switch {
	case r.isAdHoc:
		p.executeSpotlightAction(proactive.Action{}, q)
	case r.isSuggestion:
		p.executeSpotlightSuggestion(r.suggestion)
	default:
		p.executeSpotlightAction(r.action, "")
	}
}

func clampToDisplay(x, y, w, h int) (int, int) {
	if !mygo.App.IsReady() {
		return x, y
	}
	disp := mygo.Screen.DisplayNearestPoint(mygo.Point{X: x, Y: y})
	wa := disp.WorkArea
	if wa.Width <= 0 || wa.Height <= 0 {
		return x, y
	}
	if x+w > wa.X+wa.Width-8 {
		x = wa.X + wa.Width - w - 8
	}
	if x < wa.X+8 {
		x = wa.X + 8
	}
	if y+h > wa.Y+wa.Height-8 {
		y = wa.Y + wa.Height - h - 8
	}
	if y < wa.Y+8 {
		y = wa.Y + 8
	}
	return x, y
}

func (p *Plugin) clearSelectionProposals() {
	p.spotTriage.Cancel()
	p.spotProposals = nil
	p.spotTriageErr = ""
}

func (p *Plugin) selectionChanged() {
	p.clearSelectionProposals()
	p.spotHighlight = 0
	p.spotSuggestions = p.computeSuggestions(p.spotSel)
}

func (p *Plugin) stepSelection(step int) {
	p.spotScroll = true
	q := strings.TrimSpace(p.spotQuery)
	n := len(p.buildSpotlightRows(q))
	if n == 0 {
		return
	}
	if !p.expanded && q == "" {
		p.expanded = true
		p.spotHighlight = 0
		if step < 0 {
			p.spotHighlight = n - 1
		}
		return
	}
	p.spotHighlight = (p.spotHighlight + n + step) % n
}

func (p *Plugin) submitSelection() {
	q := strings.TrimSpace(p.spotQuery)
	if !p.expanded && q == "" {
		if actions := p.quickActions(); len(actions) > 0 {
			actions[0].run()
		}
		return
	}
	rows := p.buildSpotlightRows(q)
	if p.spotHighlight >= 0 && p.spotHighlight < len(rows) {
		p.triggerSpotlightRow(rows[p.spotHighlight], q)
	}
}

func (p *Plugin) pinButton(c *ui.Context) {
	pal := native.PaletteFor(c)
	label, icon := "Pin", iconPin()
	if p.spotPinned {
		label, icon = "Pinned", iconStarOn()
	}
	b := iconButton(c, pal, label, icon, native.ButtonGhost, func() {
		p.spotPinned = !p.spotPinned
		p.syncOverlayFlag()
	})
	if p.spotPinned {
		b.TextColor(pal.Orange)
	}
}

func (p *Plugin) undoButton(c *ui.Context) {
	pal := native.PaletteFor(c)
	label, tooltip := "Undo Replace", "Undo Replace"
	if p.spotEditFailed {
		label, tooltip = "Text changed, can't undo", "Text changed, can't undo"
	}
	b := native.Button(c, "", native.ButtonSecondary).Label(label).Tooltip(tooltip).Height(28).Padding(0, 9).Center().Shrink(0)
	b.Children(func() {
		color := pal.Text
		if p.spotEditFailed {
			color = pal.Danger
		}
		ui.Icon(c, iconUndo()).Width(15).Height(15).TextColor(color)
	})
	b.OnClick(func() { p.applySpotlightReplace(true) })
}

func (p *Plugin) selectionControls(c *ui.Context) {
	pal := native.PaletteFor(c)
	ui.Row(c).FillWidth().AlignItems(ui.Center).Wrap().Gap(8).Children(func() {
		if p.spotRunning {
			iconButton(c, pal, "Stop", iconStop(), native.ButtonSecondary, func() { p.cancelSpotlightRun(); p.spotStage = spotInput })
		} else {
			if p.spotApplied != "" {
				p.undoButton(c)
			} else if p.spotSel.Writable && p.spotMode == proactive.OutputReplace && !p.spotHasCal && p.spotOutput != "" && p.spotErr == "" {
				label := "Replace"
				if p.spotEditFailed {
					label = "Retry Replace"
				}
				native.Button(c, label, native.ButtonPrimary).OnClick(func() { p.applySpotlightReplace(false) })
			}
			iconButton(c, pal, "Edit source", iconPen(), native.ButtonGhost, func() { p.spotStage = spotInput; p.spotFocus = true })
			if p.spotOutput != "" {
				iconButton(c, pal, "Canvas", iconExpand(), native.ButtonGhost, p.keepSelectionResult)
			}
		}
		ui.Spacer(c)
		p.pinButton(c)
	})
}

func (p *Plugin) keepSelectionResult() {
	p.setSource(p.spotSel.Text)
	p.outputText, p.selectedAction, p.activeTitle, p.activeKind = p.spotOutput, p.spotActionID, p.spotTitle, p.spotKind
	p.outputErr, p.elapsedMs, p.agentSteps = p.spotErr, p.spotElapsedMs, p.spotSteps
	p.hasCalendar, p.calendarDraft, p.calTask = p.spotHasCal, p.spotCalDraft, p.spotCalTask
	p.calendarSaved, p.calendarErr = p.spotCalSaved, p.spotCalErr
	p.diffSpans = p.spotDiffSpans
	p.conversation = p.spotHistory
	if p.spotWebHTML != "" {
		p.wbWebView, p.spotWebView = p.spotWebView, p.wbWebView
		p.wbWebViewHTML = p.spotWebHTML
	}
	p.endSelection()
}
