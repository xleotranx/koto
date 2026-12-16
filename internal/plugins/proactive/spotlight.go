package proactive

import (
	"context"
	"fmt"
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
	"github.com/egoist/mygo/ui/markdown"
)

const (
	spotlightWidth  = 580
	spotlightHeight = 436
	triggerWidth    = 146
	triggerHeight   = 34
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
	p.spotWin = mygo.NewWindow(mygo.WindowOptions{
		Title:             "Koto Spotlight",
		Width:             spotlightWidth,
		Height:            spotlightHeight,
		Panel:             true,
		Frameless:         true,
		Transparent:       true,
		Hidden:            true,
		AlwaysOnTop:       true,
		DisableResize:     true,
		DisableMinimize:   true,
		DisableMaximize:   true,
		DisableFullScreen: true,
		CornerRadius:      14,
		Vibrancy:          mygo.VibrancyGlass,
		Content:           ui.View(p.spotlightView),
	})
	if p.spotWin != nil {
		p.spotWebView, _ = p.spotWin.NewWebView(mygo.WebViewOptions{})
	}

	p.trigWin = mygo.NewWindow(mygo.WindowOptions{
		Title:             "Koto Trigger",
		Width:             triggerWidth,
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
	p.bridge.StartMouseMonitor(func(pt platform.Point, raw platform.CapturedSelection) {
		p.ctx.Post(func() {
			p.onMouseSelection(pt, proactive.SelectionContext{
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
					p.host.SetHidden(false)
					p.host.ShowPage(workbenchPageID)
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
		ID:      "koto-tray",
		Title:   "Koto",
		ToolTip: "Koto — Proactive Actions",
		Menu:    mygo.NewMenu(items),
	})
	if err == nil {
		p.tray = tray
	}
}

func (p *Plugin) onMouseSelection(pt platform.Point, sel proactive.SelectionContext) {
	if !p.setTrigger.Get() || strings.TrimSpace(sel.Text) == "" {
		p.bridge.ReleaseTarget(sel.TargetID)
		return
	}
	if p.spotWin != nil && p.spotWin.IsVisible() {
		p.bridge.ReleaseTarget(sel.TargetID)
		return
	}
	p.bridge.ReleaseTarget(p.trigSel.TargetID)
	p.trigSel = sel
	p.trigAnchor = pt
	p.showTriggerAt(pt)
}

func (p *Plugin) showTriggerAt(pt platform.Point) {
	if p.trigWin == nil {
		return
	}
	x, y := clampToDisplay(pt.X+10, pt.Y+14, triggerWidth, triggerHeight)
	p.trigWin.SetPosition(x, y)
	p.trigWin.ShowInactive()
	p.trigWin.Invalidate()
	p.bridge.SetOverlayVisible(true)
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
		(p.spotWin != nil && p.spotWin.IsVisible() && !p.spotPinned)
	p.bridge.SetOverlayVisible(vis)
}

func (p *Plugin) dismissUnpinnedOverlays() {
	if p.trigWin != nil && p.trigWin.IsVisible() {
		p.hideTrigger()
	}
	if p.spotWin != nil && p.spotWin.IsVisible() && !p.spotPinned {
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
	p.spotAnchor = anchor
	p.spotStage = spotInput
	p.spotQuery = ""
	p.spotHighlight = 0
	p.spotActionID = ""
	p.spotAdHocPrompt = ""
	p.spotKind = ""
	p.spotApplied = ""
	p.spotPinned = false
	p.spotFollowup = ""
	p.spotClipPreview = ""
	p.resetSpotlightResult()

	if strings.TrimSpace(sel.Text) == "" {
		if !p.headless && mygo.App.IsReady() {
			if txt := strings.TrimSpace(mygo.Clipboard.ReadText()); txt != "" {
				p.spotClipPreview = txt
			}
		}
	}

	p.spotSuggestions = p.computeSuggestions(sel)

	if p.spotWin != nil {
		x, y := clampToDisplay(anchor.X-spotlightWidth/2, anchor.Y+18, spotlightWidth, spotlightHeight)
		p.spotWin.SetPosition(x, y)
		p.spotWin.Show()
		p.spotWin.Focus()
		p.spotWin.Invalidate()
	}
	p.syncOverlayFlag()
}

func (p *Plugin) hideSpotlight() {
	p.cancelSpotlightRun()
	p.bridge.ReleaseTarget(p.spotSel.TargetID)
	p.spotSel = proactive.SelectionContext{}
	p.spotStage = spotOff
	if p.spotWin != nil && p.spotWin.IsVisible() {
		p.spotWin.Hide()
	}
	p.syncOverlayFlag()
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
			p.spotAdHocPrompt = s.Title
			p.spotKind = s.Kind
			p.spotErr = err.Error()
			if p.spotWin != nil {
				p.spotWin.Invalidate()
			}
		})
		return
	}
	if s.Kind == proactive.ActionLocal && s.RunLocal != nil {
		p.cancelSpotlightRun()
		p.resetSpotlightResult()
		res, err := s.RunLocal(context.Background(), p.spotSel)
		p.spotStage = spotResult
		p.spotActionID = s.ActionID
		p.spotAdHocPrompt = s.Title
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
		if p.spotWin != nil {
			p.spotWin.Invalidate()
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
	if text == "" && adHocPrompt != "" {
		text = adHocPrompt
		adHocPrompt = ""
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
	p.spotAdHocPrompt = adHocPrompt
	p.spotKind = act.Kind
	p.spotMode = act.OutputMode
	p.spotRunning = true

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
			if p.spotWin != nil {
				p.spotWin.Invalidate()
			}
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
		if p.spotWin != nil {
			p.spotWin.Invalidate()
		}
	})
}

func (p *Plugin) streamToSpotlight(scope *kernel.Scope, gen uint64) func(string) {
	return streamTo(scope, func(text string) {
		if p.spotGen != gen || !p.spotRunning {
			return
		}
		p.spotOutput = text
		if p.spotWin != nil {
			p.spotWin.Invalidate()
		}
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
	writable := p.spotSel.Writable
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
						if p.spotWin != nil {
							p.spotWin.Invalidate()
						}
					}
				})
			},
		})
	}, func(out agent.Outcome, err error) {
		p.spotRunning = false
		if err != nil {
			p.spotErr = friendlyLLMError(err)
			if p.spotWin != nil {
				p.spotWin.Invalidate()
			}
			return
		}
		p.spotSteps = out.Steps
		p.spotOutput = out.Text
		p.spotElapsedMs = out.ElapsedMs
		if out.Replacement != "" {
			p.spotOutput = out.Replacement
			p.spotDiffSpans = detect.WordDiff(text, out.Replacement)
		} else {
			p.spotDiffSpans = detect.WordDiff(text, out.Text)
		}
		if out.Calendar != nil {
			p.spotCalDraft = *out.Calendar
			p.spotHasCal = true
		}
		if out.MagicInkRaw != "" {
			p.spotKind = proactive.ActionMagicInk
			p.renderSpotlightMagicInk(out.MagicInkKind, out.MagicInkRaw)
		}
		p.autoCopySpotlight()
		if act.ID != "" && act.ID != "adhoc" {
			_ = p.db.RecordUsage(act.ID)
			p.reloadActions()
		}
		p.recordHistory(act, appName, text, p.spotOutput, model, out.ElapsedMs)
		if p.spotWin != nil {
			p.spotWin.Invalidate()
		}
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
			if p.spotWin != nil {
				p.spotWin.Invalidate()
			}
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
		if p.spotWin != nil {
			p.spotWin.Invalidate()
		}
	})
}

func (p *Plugin) renderSpotlightMagicInk(presetID, raw string) {
	if presetID == "" {
		presetID = "magic-widget"
	}
	htmlDoc := magicink.RenderWidget(presetID, raw, p.isDark())
	p.spotWebHTML = htmlDoc
	if p.spotWebView == nil {
		return
	}
	path, err := p.writeMagicInkFile("spotlight.html", htmlDoc)
	if err == nil {
		_ = p.spotWebView.Page().LoadFile(path)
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
	ok := p.bridge.ReplaceText(p.spotSel.TargetID, p.spotSel.Text, text, undo)
	p.spotEditFailed = !ok
	if ok {
		p.spotApplied = text
		if undo {
			p.spotApplied = ""
		}
	}
	if p.spotWin != nil {
		p.spotWin.Invalidate()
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
		if p.spotCalTask != task {
			if err != nil {
				p.calendarFailedToast(d, err)
			}
			return
		}
		if err != nil {
			p.spotCalErr = err.Error()
		} else {
			p.spotCalSaved = true
		}
		if p.spotWin != nil {
			p.spotWin.Invalidate()
		}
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

	root := ui.Row(c).Fill().Padding(4, 8).Gap(4).AlignItems(ui.Center).
		Background(pal.PanelBg).Border(1, pal.Hairline).Radius(17)
	root.Children(func() {
		c.Key("trig:quick")
		qBtn := ui.ButtonBase(c).Label(quickName).Height(26).Padding(0, 8).Radius(13).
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
			ui.Row(c).Gap(4).AlignItems(ui.Center).Children(func() {
				ui.Icon(c, iconSparkles()).Width(13).Height(13).TextColor(pal.Orange)
				ui.Text(c, quickName).FontSize(12).FontWeight(500).TextColor(pal.Text).SingleLine()
			})
		})

		c.Key("trig:ask")
		aBtn := ui.ButtonBase(c).Label("Ask").Height(26).Padding(0, 7).Radius(13).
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
			ui.Text(c, "Ask").FontSize(11.5).TextColor(pal.Muted)
		})
	})
}

func (p *Plugin) spotlightView(c *ui.Context) {
	pal := p.applyFloatingTheme(c)
	root := ui.Column(c).Fill().Background(pal.PanelBg).Border(1, pal.Hairline).Radius(14)
	if root.OverlayShortcut(0, ui.KeyEscape) {
		p.hideSpotlight()
		return
	}
	root.Children(func() {
		ui.Row(c).FillWidth().Padding(10, 14).Gap(8).AlignItems(ui.Center).
			BorderColor(pal.Hairline).BorderWidth(0, 0, 1, 0).Children(func() {
			ui.Icon(c, iconSparkles()).Width(15).Height(15).TextColor(pal.Orange)
			if strings.TrimSpace(p.spotSel.Text) != "" {
				if p.spotSel.AppName != "" {
					ui.Text(c, p.spotSel.AppName).FontSize(11.5).FontWeight(600).TextColor(pal.Orange)
				}
				ui.Text(c, previewLine(p.spotSel.Text, 54)).FontSize(12).TextColor(pal.Muted).Width(0).Grow(1).SingleLine()
				if p.spotSel.Writable {
					ui.Text(c, "Replaceable").FontSize(11).FontWeight(600).TextColor(pal.GreenBadge)
				}
			} else {
				ui.Text(c, "Scratchpad").FontSize(12).FontWeight(600).TextColor(pal.Muted)
				ui.Spacer(c)
				if p.spotClipPreview != "" {
					c.Key("spot:use-clip")
					native.Button(c, "Use Clipboard", native.ButtonSecondary).Height(24).Padding(0, 8).OnClick(func() {
						p.openSpotlightWithSelection(proactive.SelectionContext{
							Text:    p.spotClipPreview,
							AppName: "Clipboard",
							Source:  "clipboard",
						}, p.spotAnchor)
					})
				}
			}
			c.Key("spot:close")
			closeBtn := ui.ButtonBase(c).Label("Close").Width(24).Height(24).Radius(6).Center().Cursor(ui.CursorPointer)
			if closeBtn.Hovered() {
				closeBtn.Background(pal.Hover)
			}
			closeBtn.OnClick(p.hideSpotlight)
			closeBtn.Children(func() {
				ui.Icon(c, iconClose()).Width(13).Height(13).TextColor(pal.Muted)
			})
		})

		if p.spotStage == spotResult {
			p.spotlightResultView(c, pal)
		} else {
			p.spotlightInputView(c, pal)
		}
	})
}

type spotlightRow struct {
	isSuggestion bool
	suggestion   proactive.Suggestion
	action       proactive.Action
	isAdHoc      bool
}

func (p *Plugin) spotlightInputView(c *ui.Context, pal native.Palette) {
	ui.Row(c).FillWidth().Padding(10, 14).Gap(8).AlignItems(ui.Center).
		BorderColor(pal.Hairline).BorderWidth(0, 0, 1, 0).Children(func() {
		c.Key("spot:query")
		box := native.TextBox(c, &p.spotQuery, native.TextBoxOptions{LeadingIcon: iconSearch()}).
			Width(0).Grow(1).Placeholder("Turn this into… (checklist, table, calendar, micro-app, rewrite)")
		box.Focus()
		q := strings.TrimSpace(p.spotQuery)
		rows := p.buildSpotlightRows(q)
		if len(rows) > 0 && p.spotHighlight >= len(rows) {
			p.spotHighlight = 0
		}
		box.OnShortcut(0, ui.KeyDown, func() {
			if len(rows) > 0 {
				p.spotHighlight = (p.spotHighlight + 1) % len(rows)
			}
		})
		box.OnShortcut(0, ui.KeyUp, func() {
			if len(rows) > 0 {
				p.spotHighlight = (p.spotHighlight + len(rows) - 1) % len(rows)
			}
		})
		box.OnSubmit(func() {
			if len(rows) > 0 && p.spotHighlight >= 0 && p.spotHighlight < len(rows) {
				p.triggerSpotlightRow(rows[p.spotHighlight], q)
			} else if q != "" {
				p.executeSpotlightAction(proactive.Action{}, q)
			}
		})
	})

	q := strings.TrimSpace(p.spotQuery)
	rows := p.buildSpotlightRows(q)
	ui.Scroll(c.Key("spot:list")).Fill().Padding(8, 10).Children(func() {
		ui.Column(c).FillWidth().Gap(4).Children(func() {
			for i, r := range rows {
				c.Key(fmt.Sprintf("srow:%d", i))
				selected := i == p.spotHighlight
				rCopy := r
				btn := ui.ButtonBase(c).Label("Spotlight item").FillWidth().Padding(8, 10).Radius(8).Cursor(ui.CursorPointer)
				if selected {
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
							ui.Text(c, "Enter").FontSize(11).TextColor(pal.Muted)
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

func (p *Plugin) spotlightResultView(c *ui.Context, pal native.Palette) {
	act, hasAct := p.findAction(p.spotActionID)
	title := p.spotAdHocPrompt
	if hasAct {
		title = act.Name
	}
	if title == "" {
		title = "Outcome"
	}

	ui.Row(c).FillWidth().Padding(8, 14).Gap(8).AlignItems(ui.Center).
		BorderColor(pal.Hairline).BorderWidth(0, 0, 1, 0).Children(func() {
		c.Key("spot:back")
		native.Button(c, "Back", native.ButtonGhost).Height(24).Padding(0, 8).OnClick(func() {
			p.cancelSpotlightRun()
			p.spotStage = spotInput
		})
		ui.Text(c, title).FontSize(13).FontWeight(600).TextColor(pal.Text).Width(0).Grow(1).SingleLine()
		if p.spotRunning {
			ui.Text(c, "Working…").FontSize(11.5).TextColor(pal.Orange)
		} else if p.spotCopied {
			ui.Text(c, "Copied").FontSize(11.5).TextColor(pal.GreenBadge)
		} else if p.spotElapsedMs > 0 {
			ui.Text(c, fmt.Sprintf("%d ms", p.spotElapsedMs)).FontSize(11.5).TextColor(pal.Muted)
		}
		c.Key("spot:pin")
		pinLbl := "Pin"
		if p.spotPinned {
			pinLbl = "Pinned"
		}
		native.Button(c, pinLbl, native.ButtonGhost).Height(24).Padding(0, 8).OnClick(func() {
			p.spotPinned = !p.spotPinned
			p.syncOverlayFlag()
		})
	})

	ui.Scroll(c.Key("spot:res-scroll")).Fill().Padding(14).Children(func() {
		if len(p.spotSteps) > 0 {
			renderToolSteps(c, pal, p.spotSteps)
		}
		switch {
		case p.spotErr != "":
			ui.Text(c, p.spotErr).FontSize(13).TextColor(pal.Danger)
		case p.spotKind == proactive.ActionMagicInk && p.spotWebView != nil && p.spotWebHTML != "" && !p.spotRunning:
			c.Key("spot:magicink-wv")
			ui.WebView(c, p.spotWebView).FillWidth().Height(230)
		case p.spotHasCal:
			p.renderCalendarCard(c, pal, p.spotCalDraft, p.spotCalSaved, p.spotCalErr, p.confirmSpotlightCalendar)
		case p.spotShowDiff && len(p.spotDiffSpans) > 0:
			renderWordDiff(c, pal, p.spotDiffSpans)
		case p.spotOutput != "":
			th := native.MarkdownTheme(pal)
			opts := &p.spotMarkdown
			opts.Theme = &th
			if p.spotRunning {
				markdown.Stream(c, p.spotOutput, opts)
			} else {
				markdown.View(c, p.spotOutput, opts)
			}
		default:
			ui.Text(c, "Working…").FontSize(13).TextColor(pal.Muted)
		}
	})

	if !p.spotRunning && p.spotOutput != "" {
		if len(p.spotHistory) > 0 && !p.spotHasCal {
			ui.Row(c).FillWidth().Padding(6, 14).Gap(6).AlignItems(ui.Center).
				BorderColor(pal.Hairline).BorderWidth(1, 0, 0, 0).Children(func() {
				for _, chip := range []string{"Shorter", "Casual", "Formal"} {
					c.Key("sref:" + chip)
					ch := chip
					native.Button(c, ch, native.ButtonGhost).Height(22).Padding(0, 6).OnClick(func() {
						p.runSpotlightFollowup("Make the previous output " + strings.ToLower(ch) + ".")
					})
				}
				c.Key("spot:followup")
				native.TextBox(c, &p.spotFollowup, native.TextBoxOptions{}).
					Width(0).Grow(1).Placeholder("Follow up…").
					OnSubmit(func() { p.runSpotlightFollowup(p.spotFollowup) })
			})
		}

		ui.Row(c).FillWidth().Padding(8, 14).Gap(8).AlignItems(ui.Center).
			BorderColor(pal.Hairline).BorderWidth(1, 0, 0, 0).Children(func() {
			if len(p.spotDiffSpans) > 0 && !p.spotHasCal {
				c.Key("spot:diff")
				lbl := "Diff"
				if p.spotShowDiff {
					lbl = "Text"
				}
				native.Button(c, lbl, native.ButtonGhost).Height(26).Padding(0, 8).OnClick(func() {
					p.spotShowDiff = !p.spotShowDiff
				})
			}
			c.Key("spot:speak")
			native.Button(c, "Speak", native.ButtonGhost).Height(26).Padding(0, 8).OnClick(p.speakActive)

			c.Key("spot:openwb")
			native.Button(c, "Canvas", native.ButtonGhost).Height(26).Padding(0, 8).OnClick(func() {
				p.inputText = p.spotSel.Text
				p.outputText = p.spotOutput
				p.selectedAction = p.spotActionID
				p.activeTitle = title
				p.activeKind = p.spotKind
				p.lastInputHash = ""
				p.activeTab = tabRun
				p.hideSpotlight()
				p.host.SetHidden(false)
				p.host.ShowPage(workbenchPageID)
			})

			ui.Spacer(c)

			c.Key("spot:copy")
			native.Button(c, "Copy", native.ButtonSecondary).Height(28).Padding(0, 12).OnClick(func() {
				_ = p.host.Copy(p.spotOutput)
				p.hideSpotlight()
			})

			if p.spotSel.Writable && (p.spotApplied != "" || p.spotMode == proactive.OutputReplace && !p.spotHasCal) {
				if p.spotApplied != "" {
					c.Key("spot:undo")
					lbl := "Undo Replace"
					if p.spotEditFailed {
						lbl = "Text changed, can't undo"
					}
					native.Button(c, lbl, native.ButtonSecondary).Height(28).Padding(0, 12).OnClick(func() {
						p.applySpotlightReplace(true)
					})
				} else {
					c.Key("spot:replace")
					lbl := "Replace"
					if p.spotEditFailed {
						lbl = "Retry Replace"
					}
					native.Button(c, lbl, native.ButtonPrimary).Height(28).Padding(0, 14).OnClick(func() {
						p.applySpotlightReplace(false)
					})
				}
			}
		})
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
