package proactive

import (
	"context"
	"encoding/json"
	"math"
	"slices"
	"strings"

	"koto/internal/contract/proactive"
	"koto/internal/platform"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
	"github.com/xleotranx/wada-kit/kernel"
	"github.com/xleotranx/wada-kit/native"
)

const (
	pillHeight    = 32
	pillGap       = 14
	pillMaxLabel  = 220
	dropWidth     = 248
	dropMaxHeight = 380
)

type ignoredApp struct {
	BundleID string `json:"bundle_id"`
	AppName  string `json:"app_name"`
}

func (p *Plugin) initTriggerSurfaces() {
	if p.panel != nil {
		p.ctx.OnDispose(p.panel.OnHide(p.onPanelHide))
	}
	p.pillWidth = 160
	p.pillWin = mygo.NewWindow(mygo.WindowOptions{
		Title:             "Koto",
		Width:             p.pillWidth,
		Height:            pillHeight,
		Panel:             true,
		Frameless:         true,
		Transparent:       true,
		Hidden:            true,
		AlwaysOnTop:       true,
		DisableResize:     true,
		DisableMinimize:   true,
		DisableMaximize:   true,
		DisableFullScreen: true,
		CornerRadius:      16,
		Vibrancy:          mygo.VibrancyGlass,
		Content:           ui.View(p.pillView),
	})

	p.dropHeight = 240
	if p.panel == nil {
		p.ensureDropWin()
	}

	p.syncIgnoredBundles()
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
		p.ctx.Post(p.dismissTrigger)
	})
}

func (p *Plugin) closeTriggerSurfaces() {
	p.bridge.StopMouseMonitor()
	p.dismissTrigger()
	if p.dropWin != nil {
		p.dropWin.Destroy()
		p.dropWin = nil
	}
	if p.pillWin != nil {
		p.pillWin.Destroy()
		p.pillWin = nil
	}
	p.endSelection()
}

func (p *Plugin) ensureDropWin() {
	if p.dropWin != nil {
		return
	}
	p.dropWin = mygo.NewWindow(mygo.WindowOptions{
		Title:             "Koto Quick Actions",
		Width:             dropWidth,
		Height:            p.dropHeight,
		Panel:             true,
		Frameless:         true,
		Transparent:       true,
		Hidden:            true,
		AlwaysOnTop:       true,
		DisableResize:     true,
		DisableMinimize:   true,
		DisableMaximize:   true,
		DisableFullScreen: true,
		CornerRadius:      12,
		Vibrancy:          mygo.VibrancyGlass,
		Content:           ui.View(p.dropdownView),
	})
}

func (p *Plugin) ignoredApps() []ignoredApp {
	if p.setIgnoredApps == nil {
		return nil
	}
	raw := strings.TrimSpace(p.setIgnoredApps.Get())
	if p.ignoredLoaded && raw == p.ignoredRaw {
		return p.ignoredCache
	}
	p.ignoredLoaded = true
	p.ignoredRaw = raw
	if raw == "" {
		p.ignoredCache = nil
		return nil
	}
	var list []ignoredApp
	if err := json.Unmarshal([]byte(raw), &list); err != nil {
		p.ignoredCache = nil
		return nil
	}
	p.ignoredCache = list
	return list
}

func (p *Plugin) saveIgnoredApps(list []ignoredApp) {
	if p.setIgnoredApps == nil {
		return
	}
	if len(list) == 0 {
		_ = p.setIgnoredApps.Set("")
		p.ignoredLoaded = true
		p.ignoredRaw = ""
		p.ignoredCache = nil
		return
	}
	raw, err := json.Marshal(list)
	if err == nil {
		s := string(raw)
		_ = p.setIgnoredApps.Set(s)
		p.ignoredLoaded = true
		p.ignoredRaw = s
		p.ignoredCache = slices.Clone(list)
	}
}

func (p *Plugin) isAppIgnored(bundleID string) bool {
	if strings.TrimSpace(bundleID) == "" {
		return false
	}
	for _, a := range p.ignoredApps() {
		if strings.EqualFold(a.BundleID, bundleID) {
			return true
		}
	}
	return false
}

func (p *Plugin) ignoreApp(bundleID, appName string) {
	bundleID = strings.TrimSpace(bundleID)
	if bundleID == "" {
		return
	}
	list := slices.Clone(p.ignoredApps())
	if slices.ContainsFunc(list, func(a ignoredApp) bool { return strings.EqualFold(a.BundleID, bundleID) }) {
		return
	}
	if strings.TrimSpace(appName) == "" {
		appName = bundleID
	}
	list = append(list, ignoredApp{BundleID: bundleID, AppName: appName})
	p.saveIgnoredApps(list)
	p.syncIgnoredBundles()
}

func (p *Plugin) unignoreApp(bundleID string) {
	list := slices.DeleteFunc(slices.Clone(p.ignoredApps()), func(a ignoredApp) bool {
		return strings.EqualFold(a.BundleID, bundleID)
	})
	p.saveIgnoredApps(list)
	p.syncIgnoredBundles()
}

func (p *Plugin) syncIgnoredBundles() {
	apps := p.ignoredApps()
	ids := make([]string, 0, len(apps))
	for _, a := range apps {
		if id := strings.TrimSpace(a.BundleID); id != "" {
			ids = append(ids, id)
		}
	}
	p.bridge.SetIgnoredBundles(ids)
}

func (p *Plugin) setSelectionTrigger(on bool) {
	if p.setTrigger != nil {
		_ = p.setTrigger.Set(on)
	}
	p.bridge.SetMouseMonitorEnabled(on)
	if !on {
		p.dismissTrigger()
	}
	if p.trayTriggerItem != nil {
		p.trayTriggerItem.SetChecked(on)
	}
}

func (p *Plugin) onMouseSelection(pt platform.Point, upward bool, sel proactive.SelectionContext) {
	if !p.setTrigger.Get() || strings.TrimSpace(sel.Text) == "" || p.isAppIgnored(sel.BundleID) {
		p.bridge.ReleaseTarget(sel.TargetID)
		return
	}
	p.showPillForSelection(pt, upward, sel)
}

func (p *Plugin) showPillForSelection(pt platform.Point, upward bool, sel proactive.SelectionContext) {
	if strings.TrimSpace(sel.Text) == "" {
		p.bridge.ReleaseTarget(sel.TargetID)
		return
	}
	if p.selection.TargetID != 0 && p.selection.TargetID != sel.TargetID {
		p.bridge.ReleaseTarget(p.selection.TargetID)
	}
	p.decideTask.Cancel()
	p.captureTask.Cancel()
	p.panelOwnsSelection = false
	p.selection = sel
	p.triggerPt = pt
	p.triggerUpward = upward
	p.dropdownOpen = false
	p.pillHovered = false
	p.dropAskDraft = ""
	p.aiPickID = ""
	p.selSuggestions = p.computeSuggestions(sel)
	p.pillPrimary = p.resolveInstantAction(sel, p.selSuggestions)

	if p.dropWin != nil && p.dropWin.IsVisible() {
		p.dropWin.Hide()
	}
	if p.pillWin != nil {
		p.placePill()
		p.pillWin.ShowInactive()
		p.pillWin.Invalidate()
	}
	p.syncOverlayFlag()
	p.scheduleAIDecision(sel)
}

func (p *Plugin) triggerFromShortcut() {
	p.dismissTrigger()
	bridge := p.bridge
	type captureOut struct {
		sel platform.CapturedSelection
		pt  platform.Point
	}
	kernel.Go(p.ctx, &p.captureTask, func(context.Context) (captureOut, error) {
		raw := bridge.CaptureSelection(true)
		return captureOut{sel: raw, pt: bridge.CursorPos()}, nil
	}, func(out captureOut, _ error) {
		raw := out.sel
		if strings.TrimSpace(raw.Text) != "" {
			sel := proactive.SelectionContext{
				Text:     raw.Text,
				AppName:  raw.AppName,
				BundleID: raw.BundleID,
				Writable: raw.Writable,
				TargetID: raw.TargetID,
				Source:   "selection",
			}
			p.selSuggestions = p.computeSuggestions(sel)
			p.pillPrimary = p.resolveInstantAction(sel, p.selSuggestions)
			p.openPanelForSelection(sel, out.pt)
			return
		}
		p.bridge.ReleaseTarget(raw.TargetID)
		p.showTab(tabRun)
	})
}

func pillOrigin(pt platform.Point, upward bool) (x, y int) {
	if upward {
		return pt.X, pt.Y - pillGap - pillHeight
	}
	return pt.X + 10, pt.Y + pillGap
}

func (p *Plugin) placePill() {
	if p.pillWin == nil {
		return
	}
	x, y := pillOrigin(p.triggerPt, p.triggerUpward)
	x, y = clampToDisplay(x, y, p.pillWidth, pillHeight)
	p.pillWin.SetBounds(mygo.Rectangle{X: x, Y: y, Width: p.pillWidth, Height: pillHeight})
}

func (p *Plugin) fitPill(width int) {
	if width == p.pillWidth || width <= 0 {
		return
	}
	p.pillWidth = width
	if p.pillWin != nil {
		p.ctx.Post(p.placePill)
	}
}

func (p *Plugin) placeDropdown() {
	if p.dropWin == nil {
		return
	}
	px, py := pillOrigin(p.triggerPt, p.triggerUpward)
	px, py = clampToDisplay(px, py, p.pillWidth, pillHeight)
	x, y := px, py+pillHeight+6
	if mygo.App.IsReady() {
		area := mygo.Screen.DisplayNearestPoint(mygo.Point{X: px, Y: py}).WorkArea
		if area.Height > 0 && y+p.dropHeight > area.Y+area.Height-8 {
			y = py - p.dropHeight - 6
		}
	}
	x, y = clampToDisplay(x, y, dropWidth, p.dropHeight)
	p.dropWin.SetBounds(mygo.Rectangle{X: x, Y: y, Width: dropWidth, Height: p.dropHeight})
}

func (p *Plugin) fitDropdown(height int) {
	h := min(max(height, 80), dropMaxHeight)
	if h == p.dropHeight {
		return
	}
	p.dropHeight = h
	if p.dropWin != nil && p.dropdownOpen {
		p.ctx.Post(p.placeDropdown)
	}
}

func (p *Plugin) togglePillDropdown() {
	if p.panel != nil {
		sel := p.selection
		pt := p.triggerPt
		p.hideTriggerWindowsOnly()
		p.openPanelForSelection(sel, pt)
		return
	}
	p.dropdownOpen = !p.dropdownOpen
	if p.dropWin == nil && mygo.App.IsReady() && !p.headless {
		p.ensureDropWin()
	}
	if p.dropWin == nil {
		return
	}
	if !p.dropdownOpen {
		p.dropWin.Hide()
		return
	}
	p.placeDropdown()
	p.dropWin.ShowInactive()
	p.dropWin.Invalidate()
}

func (p *Plugin) dismissTrigger() {
	p.decideTask.Cancel()
	p.captureTask.Cancel()
	p.dropdownOpen = false
	p.pillHovered = false
	if p.dropWin != nil && p.dropWin.IsVisible() {
		p.dropWin.Hide()
	}
	if p.pillWin != nil && p.pillWin.IsVisible() {
		p.pillWin.Hide()
	}
	if !p.panelOwnsSelection {
		if p.selection.TargetID != 0 {
			p.bridge.ReleaseTarget(p.selection.TargetID)
		}
		p.selection = proactive.SelectionContext{}
		p.selSuggestions = nil
		p.aiPickID = ""
	}
	p.syncOverlayFlag()
}

func (p *Plugin) onPanelHide() {
	if p.panelOwnsSelection {
		// Restoring the editor's focus hides the popup before the Windows
		// worker can recheck the selection and paste. Defer only its release.
		if p.replaceTarget != 0 && p.selection.TargetID == p.replaceTarget {
			p.replaceHidden = true
			return
		}
		p.endSelection()
	}
}

func (p *Plugin) endSelection() {
	if p.selection.TargetID != 0 {
		p.bridge.ReleaseTarget(p.selection.TargetID)
	}
	p.selection = proactive.SelectionContext{}
	p.panelOwnsSelection = false
	p.syncOverlayFlag()
}

func (p *Plugin) syncOverlayFlag() {
	vis := (p.pillWin != nil && p.pillWin.IsVisible()) ||
		(p.dropWin != nil && p.dropWin.IsVisible())
	p.bridge.SetOverlayVisible(vis)
}

func (p *Plugin) runPillPrimary() {
	p.runPillChoice(p.pillPrimary)
}

func (p *Plugin) runPillChoice(qa quickAction) {
	sel := p.selection
	pt := p.triggerPt
	p.hideTriggerWindowsOnly()

	if qa.DeskWidgetID != "" {
		p.endSelection()
		p.feedSelectionToWidget(qa.DeskWidgetID, sel)
		return
	}

	if qa.InlineCopy && qa.Suggestion != nil && qa.Suggestion.RunLocal != nil {
		s := *qa.Suggestion
		res, err := s.RunLocal(context.Background(), sel)
		if err == nil {
			if err := p.host.Copy(res); err != nil {
				p.host.Toast(ui.Toast{Title: "Couldn't copy", Description: err.Error(), Type: native.ToastError})
			} else {
				p.host.Toast(ui.Toast{Title: "Copied " + res, Type: native.ToastSuccess})
			}
			p.endSelection()
			return
		}
	}

	if qa.Suggestion != nil && qa.Suggestion.Kind == proactive.ActionOS && qa.Suggestion.FilePath != "" {
		s := *qa.Suggestion
		p.endSelection()
		p.openPath(&p.openTask, s, func(err error) {
			if err != nil {
				p.host.Toast(ui.Toast{Title: "Couldn't open path", Description: err.Error(), Type: native.ToastError})
			}
		})
		return
	}

	p.openPanelForSelection(sel, pt)
	p.runQuickAction(qa)
}

func (p *Plugin) runPillAsk(instruction string) {
	q := strings.TrimSpace(instruction)
	if q == "" {
		return
	}
	sel := p.selection
	pt := p.triggerPt
	p.dropAskDraft = ""
	p.hideTriggerWindowsOnly()
	p.openPanelForSelection(sel, pt)
	p.runWorkbenchAction(proactive.Action{
		ID:         "custom-edit",
		Name:       "Custom edit",
		Kind:       proactive.ActionAI,
		OutputMode: proactive.OutputReplace,
		Prompt:     q + "\nReturn only the finished text.",
	})
}

func (p *Plugin) hideTriggerWindowsOnly() {
	p.decideTask.Cancel()
	p.dropdownOpen = false
	p.pillHovered = false
	if p.dropWin != nil && p.dropWin.IsVisible() {
		p.dropWin.Hide()
	}
	if p.pillWin != nil && p.pillWin.IsVisible() {
		p.pillWin.Hide()
	}
	p.syncOverlayFlag()
}

func (p *Plugin) openPanelForSelection(sel proactive.SelectionContext, pt platform.Point) {
	p.setSourceForSelection(sel)
	p.panelOwnsSelection = true
	p.activeTab = tabRun
	p.host.ShowPage(workbenchPageID)
	if p.panel != nil && sel.Source == "selection" {
		width, height := p.panel.Size()
		if width <= 0 {
			width = proactive.CompactPanelWidth
		}
		if height <= 0 {
			height = 340
		}
		x, y := clampToDisplay(pt.X-width/2, pt.Y+18, width, height)
		p.panel.SetPosition(x, y)
	}
	p.host.SetHidden(false)
}

func (p *Plugin) pillView(c *ui.Context) {
	pal := p.applyFloatingTheme(c)
	if c.Shortcut(0, ui.KeyEscape) {
		p.dismissTrigger()
	}

	qa := p.pillPrimary
	if qa.Label == "" {
		qa.Label = "Translate"
		qa.Icon = "chat"
	}

	const pad, btnPad, icon, gap = 3, 9, 14, 5
	nameW, _ := c.MeasureText(0, ui.Span{Text: qa.Label, Size: 12, Weight: 500})
	labelW := min(math.Ceil(float64(nameW))+1, pillMaxLabel)
	chevronBtnW := 24.0
	mainBtnW := labelW + icon + gap + 2*btnPad
	p.fitPill(int(mainBtnW + chevronBtnW + 2*pad + 2 + 1 + 2*2))

	root := ui.Row(c).Fill().Padding(3, pad).Gap(2).AlignItems(ui.Center).
		Background(pal.PanelBg).Border(1, pal.Hairline).Radius(16)
	p.pillHovered = root.Hovered()

	root.Children(func() {
		c.Key("pill:primary")
		qBtn := ui.ButtonBase(c).Label(qa.Label).Width(float32(mainBtnW)).Shrink(0).Height(24).Radius(12).
			Center().Cursor(ui.CursorPointer)
		if qBtn.Hovered() {
			qBtn.Background(pal.Hover)
		}
		qBtn.OnClick(p.runPillPrimary)
		qBtn.Children(func() {
			ui.Row(c).Gap(gap).AlignItems(ui.Center).Children(func() {
				ico := actionIcon(qa.Icon)
				if qa.IsAI {
					ico = iconSparkles()
				}
				icoColor := pal.Orange
				if qa.InlineCopy {
					icoColor = pal.GreenBadge
				}
				ui.Icon(c, ico).Width(icon).Height(icon).Shrink(0).TextColor(icoColor)
				ui.Text(c, qa.Label).FontSize(12).FontWeight(500).TextColor(pal.Text).Width(float32(labelW)).SingleLine()
			})
		})

		ui.Box(c).Width(1).Height(14).Shrink(0).Background(pal.Hairline)

		c.Key("pill:menu")
		cBtn := ui.ButtonBase(c).Label("Quick actions").Tooltip("Quick actions").Width(float32(chevronBtnW)).Shrink(0).Height(24).Radius(12).
			Center().Cursor(ui.CursorPointer)
		if cBtn.Hovered() || p.dropdownOpen {
			cBtn.Background(pal.Hover)
		}
		cBtn.OnClick(p.togglePillDropdown)
		cBtn.Children(func() {
			ui.Icon(c, iconDown()).Width(12).Height(12).TextColor(pal.Muted)
		})
	})
}

func (p *Plugin) dropdownView(c *ui.Context) {
	pal := p.applyFloatingTheme(c)
	if c.Shortcut(0, ui.KeyEscape) {
		p.dismissTrigger()
	}

	items := p.buildDropdownItems(p.selSuggestions, p.pillPrimary.ID, p.aiPickID)
	col := ui.Column(c.Key("drop-body")).FillWidth().Padding(6).Gap(2).
		Background(pal.PanelBg).Border(1, pal.Hairline).Radius(12)
	col.DrawOver(func(_ *ui.Painter, r ui.Rect) {
		p.fitDropdown(int(math.Ceil(float64(r.H))))
	})
	col.Children(func() {
		ui.Scroll(c.Key("drop-items")).FillWidth().MaxHeight(dropMaxHeight - 100).Children(func() {
			ui.Column(c).FillWidth().Gap(2).Children(func() {
				for _, item := range items {
					it := item
					c.Key("drop:" + it.ID)
					row := ui.ButtonBase(c).Label(it.Label).FillWidth().Height(30).Padding(0, 8).Radius(7).Cursor(ui.CursorPointer)
					if row.Hovered() {
						row.Background(pal.Hover)
					}
					row.OnClick(func() { p.runPillChoice(it) })
					row.Children(func() {
						ui.Row(c).FillWidth().Gap(8).AlignItems(ui.Center).Children(func() {
							icoColor := pal.Muted
							if it.IsAI || it.Suggestion != nil {
								icoColor = pal.Orange
							}
							ui.Icon(c, actionIcon(it.Icon)).Width(14).Height(14).Shrink(0).TextColor(icoColor)
							ui.Text(c, it.Label).FontSize(12.5).FontWeight(500).TextColor(pal.Text).Width(0).Grow(1).SingleLine()
							if it.IsAI {
								ui.Text(c, "AI").FontSize(10).FontWeight(600).TextColor(pal.Orange)
							}
						})
					})
				}
			})
		})

		ui.Box(c).FillWidth().Height(1).Background(pal.Hairline)

		ui.Row(c).FillWidth().Height(32).Padding(0, 8).Gap(6).AlignItems(ui.Center).Children(func() {
			ui.Icon(c, iconSparkles()).Width(13).Height(13).Shrink(0).TextColor(pal.Orange)
			c.Key("drop:ask")
			inp := ui.TextInputBase(c, &p.dropAskDraft).Width(0).Grow(1).Height(26).FontSize(12.5).
				TextColor(pal.Text).Placeholder("Ask Koto…")
			inp.OnClick(func() {
				if p.dropWin != nil && !p.dropWin.IsFocused() {
					p.dropWin.Focus()
				}
			})
			inp.OnSubmit(func() { p.runPillAsk(p.dropAskDraft) })
		})

		if p.selection.AppName != "" && p.selection.BundleID != "" {
			appName, bundleID := p.selection.AppName, p.selection.BundleID
			ui.Box(c).FillWidth().Height(1).Background(pal.Hairline)
			c.Key("drop:ignore")
			pause := ui.ButtonBase(c).Label("Pause on " + appName).FillWidth().Height(26).Padding(0, 8).Radius(6).Cursor(ui.CursorPointer)
			if pause.Hovered() {
				pause.Background(pal.Hover)
			}
			pause.OnClick(func() {
				p.ignoreApp(bundleID, appName)
				p.dismissTrigger()
				p.host.Toast(ui.Toast{Title: "Paused on " + appName, Description: "Re-enable in Settings → Trigger.", Type: native.ToastInfo})
			})
			pause.Children(func() {
				ui.Row(c).FillWidth().AlignItems(ui.Center).Children(func() {
					ui.Text(c, "Pause on "+appName).FontSize(11.5).TextColor(pal.Muted).SingleLine().Width(0).Grow(1)
				})
			})
		}
	})
}
