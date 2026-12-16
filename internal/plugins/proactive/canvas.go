package proactive

import (
	_ "embed"
	"encoding/json"
	"math"
	"strings"

	"koto/internal/contract/proactive"
	"koto/internal/magicink"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
	kitsettings "github.com/xleotranx/wada-kit/contract/settings"
	"github.com/xleotranx/wada-kit/kernel"
	"github.com/xleotranx/wada-kit/native"
)

//go:embed art/mark.svg
var kotoMark string

//go:embed art/tray.png
var trayIcon []byte

var mark lazySVG

func iconKoto() *ui.SVG { return mark.get(kotoMark) }

type canvasMode int

const (
	ghost canvasMode = iota
	living
	ink
)

type shortcut struct {
	label string
	icon  *ui.SVG
	run   func()
}

func (p *Plugin) setSource(text string) {
	p.cancelWorkbenchRun()
	p.resetWorkbenchOutcome()
	p.triageTask.Cancel()
	p.triaging = false
	p.proposed = nil
	p.triageErr = ""
	p.suggestions = nil
	p.lastInputHash = ""
	p.undoSource = ""
	p.inputText = text
	p.instruction = ""
}

func (p *Plugin) ask() {
	instruction := strings.TrimSpace(p.instruction)
	if instruction == "" || strings.TrimSpace(p.inputText) == "" {
		return
	}
	p.instruction = ""
	p.runWorkbenchAction(proactive.Action{ID: "custom-edit", Name: "Custom edit", Kind: proactive.ActionAI, OutputMode: proactive.OutputReplace, Prompt: instruction + "\nReturn only the finished text."})
}

func (p *Plugin) quickActions() []shortcut {
	suggestions, run, suggest := p.suggestions, p.runWorkbenchAction, p.runWorkbenchSuggestion
	if p.spotStage != spotOff {
		suggestions = p.spotSuggestions
		run = func(a proactive.Action) { p.executeSpotlightAction(a, "") }
		suggest = p.executeSpotlightSuggestion
	}
	var items []shortcut
	add := func(id, label string) {
		if act, ok := p.findAction(id); ok {
			items = append(items, shortcut{label, actionIcon(act.Icon), func() { run(act) }})
		}
	}
	for _, s := range suggestions {
		relevant := s.Kind == proactive.ActionLocal || s.Kind == proactive.ActionOS || (p.mode == ghost && s.Kind == proactive.ActionMagicInk)
		if p.mode == ink || !relevant || (p.mode == ghost && s.Kind == proactive.ActionOS) {
			continue
		}
		label := s.Title
		if s.ActionID == "local-clean-url" {
			label = "Clean link"
		}
		items = append(items, shortcut{label, iconZap(), func() { suggest(s) }})
		if p.mode == ghost || len(items) == 3 {
			break
		}
	}
	switch p.mode {
	case ghost:
		add("rewrite", "Improve")
		add("make-concise", "Shorten")
		if len(items) == 2 {
			for _, tone := range []string{"Friendly", "Formal"} {
				items = append(items, shortcut{tone, iconChat(), func() {
					run(proactive.Action{ID: "tone-" + strings.ToLower(tone), Name: tone, Kind: proactive.ActionAI, OutputMode: proactive.OutputReplace, Prompt: "Rewrite the text in a " + strings.ToLower(tone) + " tone. Preserve meaning and language. Return only the rewritten text."})
				}})
			}
		}
	case living:
		for _, s := range suggestions {
			if s.ActionID == "calendar-event" {
				return items
			}
		}
		add("calendar-event", "Calendar")
	case ink:
		add("magic-checklist", "Make checklist")
		add("magic-table", "Make table")
		add("magic-diagram", "Diagram")
		add("magic-widget", "Widget")
	}
	return items
}

func (p *Plugin) copyCanvasText(text string) {
	if err := p.host.Copy(text); err != nil {
		p.host.Toast(ui.Toast{Title: "Couldn’t copy text", Description: err.Error(), Type: native.ToastError})
		return
	}
	p.host.Toast(ui.Toast{Title: "Copied to clipboard", Type: native.ToastSuccess})
}

func (p *Plugin) runView(c *ui.Context) {
	pal := native.PaletteFor(c)
	spot := p.spotStage != spotOff
	key := "wb-run"
	result := p.hasOutcome() && !p.viewSource
	if spot {
		key = "spot-run"
		result = p.spotStage == spotResult
	} else {
		p.refreshWorkbenchSuggestions()
	}
	ui.Scroll(c.Key(key)).Fill().Children(func() {
		content := ui.Column(c.Key("panel-body")).FillWidth().Padding(12, 0, 0, 0)
		if p.fitPanel != nil {
			// Measure the intrinsic content inside the scroll view, including the
			// shell's 40-point drag strip and eight-point bottom inset.
			fit := p.fitPanel
			content.DrawOver(func(_ *ui.Painter, r ui.Rect) {
				fit(proactive.PanelWidth, min(740, int(math.Ceil(float64(r.H)))+48))
			})
		}
		content.Children(func() {
			if result {
				p.outcomeView(c, pal)
				return
			}
			p.sourceView(c, pal)
			if spot {
				p.askView(c, pal)
				if p.expanded || strings.TrimSpace(p.spotQuery) != "" {
					p.spotlightList(c, pal)
				}
				return
			}
			if p.expanded {
				p.moreView(c, pal)
			}
			if p.mode == ghost {
				p.askView(c, pal)
			} else {
				p.exampleView(c, pal)
			}
		})
	})
}

func (p *Plugin) outcomeView(c *ui.Context, pal native.Palette) {
	ui.Column(c).FillWidth().Padding(0, 12, 18, 12).Gap(12).Children(func() {
		p.renderOutput(c, pal)
		if p.spotStage == spotResult {
			p.selectionControls(c)
			return
		}
		ui.Row(c).Gap(8).AlignItems(ui.Center).Children(func() {
			if p.running {
				iconButton(c, pal, "Stop", iconStop(), native.ButtonSecondary, p.cancelWorkbenchRun)
				return
			}
			if p.outputText != "" && p.outputErr == "" && (p.activeKind == proactive.ActionAI || p.activeKind == proactive.ActionLocal) {
				native.Button(c, "Replace", native.ButtonPrimary).OnClick(func() {
					old := p.inputText
					p.setSource(p.outputText)
					p.undoSource = old
				})
			}
			iconButton(c, pal, "Edit source", iconPen(), native.ButtonGhost, func() { p.viewSource = true })
		})
	})
}

func (p *Plugin) hasOutcome() bool {
	return p.running || p.outputText != "" || p.outputErr != "" || p.hasCalendar || p.wbWebViewHTML != "" || len(p.agentSteps) > 0
}

func (p *Plugin) showTab(tab workbenchTab) {
	p.endSelection()
	p.activeTab = tab
	if tab == tabHistory {
		p.reloadHistory()
	}
	p.host.ShowPage(workbenchPageID)
	p.host.SetHidden(false)
}

func (p *Plugin) panelMenu(m *ui.Menu) {
	if m.Item("Actions").Trailing("⌘1").Chosen() {
		p.showTab(tabRun)
	}
	if m.Item("Recipes").Trailing("⌘2").Chosen() {
		p.showTab(tabRecipes)
	}
	if m.Item("History").Trailing("⌘3").Chosen() {
		p.showTab(tabHistory)
	}
	m.Separator()
	if m.Item("Spotlight…").Trailing("⌘K").Chosen() {
		p.triggerInAppSpotlight()
	}
	if p.bridge.SupportsNative() && m.Item("Scan Screen (OCR)…").Trailing("⇧⌘O").Chosen() {
		p.startScreenOCR(false)
	}
	if m.Item("Settings…").Chosen() {
		p.endSelection()
		p.host.ShowPage(kitsettings.PageID)
	}
	if m.Item("Plugin diagnostics").Chosen() {
		p.endSelection()
		for _, cmd := range kernel.Items(p.ctx, kernel.Commands) {
			if cmd.ID == "inspector.open" {
				kernel.Invoke(p.ctx, cmd, func(v kernel.Command) { v.Run() })
				break
			}
		}
	}
	m.Separator()
	if m.Item("Quit Koto").Chosen() {
		mygo.App.Quit()
	}
}

// The shell's draggable strip is the panel header on every page.
func (p *Plugin) stripView(c *ui.Context) {
	pal := native.PaletteFor(c)
	main := p.host.Page() == workbenchPageID && p.activeTab == tabRun
	if c.Shortcut(ui.Cmd, ui.KeyW) || c.Shortcut(0, ui.KeyEscape) {
		p.hideSpotlight()
	}
	if !main && p.fitPanel != nil {
		p.fitPanel(proactive.PanelWidth, 680)
	}
	ui.Row(c).Fill().Gap(4).AlignItems(ui.Center).Children(func() {
		brand := ui.ButtonBase(c.Key("koto-menu")).Label("Koto menu").Height(34).Padding(0, 6).Radius(8).Cursor(ui.CursorPointer).Menu(p.panelMenu)
		if brand.Hovered() {
			brand.Background(pal.Hover)
		}
		brand.Children(func() {
			ui.Row(c).FillHeight().Gap(5).AlignItems(ui.Center).Children(func() {
				ui.Icon(c, iconKoto()).Width(25).Height(25).TextColor(pal.Orange)
				ui.Text(c, "Koto").FontSize(18).FontWeight(650).TextColor(pal.Text)
				ui.Icon(c, iconDown()).Width(11).Height(11).TextColor(pal.Muted)
			})
		})
		ui.Spacer(c)
		if main {
			icons := []*ui.SVG{iconPen(), iconZap(), iconWand()}
			ui.Row(c).Padding(3).Gap(2).Radius(12).Background(pal.Hover).Border(1, pal.Hairline).Children(func() {
				for i, label := range []string{"Ghost Edit", "Living Actions", "Magic Ink"} {
					mode := canvasMode(i)
					b := ui.ButtonBase(c.Key("mode:" + label)).Label(label).Tooltip(label).Width(34).Height(30).Padding(0).Radius(8).Center().Cursor(ui.CursorPointer)
					color := pal.Muted
					if mode == p.mode {
						color = pal.Text
						b.Background(pal.Raised).Border(1, pal.Hairline)
					} else if b.Hovered() {
						b.Background(pal.Hover)
					}
					b.Disabled(p.spotRunning || p.spotStage == spotOff && p.running).OnClick(func() {
						if p.mode != mode {
							p.mode = mode
							p.expanded = false
							if p.spotStage != spotOff {
								p.spotStage = spotInput
								p.spotQuery = ""
								p.spotHighlight = 0
							} else {
								p.viewSource = p.hasOutcome()
							}
						}
					})
					b.Children(func() { ui.Icon(c, icons[i]).Width(16).Height(16).TextColor(color) })
				}
			})
		} else {
			back := native.Button(c, "", native.ButtonGhost).Label("‹  Back to Actions").Tooltip("Actions").Height(30).Padding(0, 8).Center().Shrink(0)
			back.Children(func() { ui.Icon(c, iconBack()).Width(16).Height(16).TextColor(pal.Text) })
			back.OnClick(func() { p.showTab(tabRun) })
		}
		ui.Spacer(c)
		themeIcon := iconMoon()
		if c.Theme().Dark {
			themeIcon = iconSun()
		}
		iconButton(c, pal, "Switch appearance", themeIcon, native.ButtonGhost, func() {
			if c.Theme().Dark {
				p.host.SetAppearance("light")
			} else {
				p.host.SetAppearance("dark")
			}
		})
		iconButton(c, pal, "Hide Koto", iconClose(), native.ButtonGhost, p.hideSpotlight)
	})
}

func (p *Plugin) sourceView(c *ui.Context, pal native.Palette) {
	spot := p.spotStage == spotInput
	text, setSource := &p.inputText, p.setSource
	label, key := "Selected text", "wb-input-area"
	if spot {
		text = &p.spotSel.Text
		key = "spot-input-area"
		if p.spotSel.AppName != "" {
			label += " · " + p.spotSel.AppName
		}
		setSource = func(value string) { *text = value; p.selectionChanged() }
	}
	ui.Column(c).FillWidth().Padding(0, 12, 18, 12).Gap(16).Children(func() {
		ui.Column(c).FillWidth().Padding(12, 16, 16, 16).Gap(6).Radius(15).Background(pal.Bg.Mix(pal.Text, .045)).Border(1, pal.Hairline).Children(func() {
			ui.Row(c).FillWidth().Gap(4).AlignItems(ui.Center).Children(func() {
				ui.Text(c, label).FontSize(13).FontWeight(500).TextColor(pal.Muted).Width(0).Grow(1).SingleLine()
				if spot {
					if p.spotApplied != "" {
						p.undoButton(c)
					} else if p.spotSel.Writable {
						ui.Icon(c, iconCheck()).Width(13).Height(13).TextColor(pal.GreenBadge).Tooltip("Replaceable")
					}
					p.pinButton(c)
				}
				if !spot && p.viewSource {
					iconButton(c, pal, "Result", iconEye(), native.ButtonGhost, func() { p.viewSource = false })
				}
				if !spot && p.undoSource != "" {
					iconButton(c, pal, "Undo", iconUndo(), native.ButtonGhost, func() { setSource(p.undoSource) })
				}
				if !spot && p.mode == ghost && *text == "" {
					iconButton(c, pal, "Try example", iconBulb(), native.ButtonGhost, func() {
						setSource("Hey team, I just wanted to check in and see if we could possibly move tomorrow’s design review to Friday afternoon. Let me know what you think!")
					})
				}
				if !p.headless && mygo.App.IsReady() {
					iconButton(c, pal, "Paste", iconPaste(), native.ButtonGhost, func() {
						if text := mygo.Clipboard.ReadText(); strings.TrimSpace(text) != "" {
							setSource(text)
						}
					})
				}
				if *text != "" {
					iconButton(c, pal, "Copy", iconCopy(), native.ButtonGhost, func() { p.copyCanvasText(*text) })
					iconButton(c, pal, "Clear", iconClose(), native.ButtonGhost, func() { setSource("") })
				}
			})
			hint := []string{"Paste or select text (" + p.hotkeyHint() + ")…", "Paste a link, JSON, token, or note…", "Paste tasks or data…"}[p.mode]
			// Bound measurement for large pastes. Text beyond the visible area
			// stays available through the editor's own scrolling.
			height := float32(190)
			if len(*text) < 4096 {
				width, _ := c.Size()
				_, measured := c.MeasureText(max(1, width-76), ui.Span{Text: *text, Size: 17})
				height = max(84, min(190, measured+6))
			}
			ui.TextAreaBase(c.Key(key), text).FillWidth().Height(height).FontSize(17).TextColor(pal.Text).Placeholder(hint).OnChange(func() {
				if spot {
					p.selectionChanged()
					return
				}
				p.undoSource = ""
				if p.viewSource {
					p.resetWorkbenchOutcome()
				}
			})
		})
		ui.Row(c).FillWidth().AlignItems(ui.Center).Wrap().Gap(8).Children(func() {
			for i, item := range p.quickActions() {
				b := ui.ButtonBase(c.Key("quick:"+item.label)).Height(36).Padding(0, 12).Radius(10).Label(item.label).Cursor(ui.CursorPointer).Center().Border(1, pal.Hairline)
				color := pal.Text
				if i == 0 {
					color = pal.Bg

					b.Background(pal.Orange)
				} else if b.Hovered() {
					b.Background(pal.Hover)
				}
				b.OnClick(func() {
					if strings.TrimSpace(*text) == "" {
						p.host.Toast(ui.Toast{Title: "Add text first"})
						return
					}
					item.run()
				})
				b.Children(func() {
					ui.Row(c).Gap(6).AlignItems(ui.Center).Children(func() {
						ui.Icon(c, item.icon).Width(16).Height(16).TextColor(color)
						ui.Text(c, item.label).FontSize(14).FontWeight(500).TextColor(color)
					})
				})
			}
			ui.Spacer(c)
			moreIcon := iconDown()
			label := "More"
			if p.expanded {
				moreIcon = iconUp()
				label = "Less"
			}
			iconButton(c, pal, label, moreIcon, native.ButtonGhost, func() {
				p.expanded = !p.expanded
				if spot {
					p.spotFocus = true
					p.spotHighlight = 0
				}
			})
		})
	})
}

func (p *Plugin) moreView(c *ui.Context, pal native.Palette) {
	ui.Column(c).FillWidth().Padding(0, 20, 16, 20).Gap(10).Children(func() {
		ui.Row(c).Gap(8).AlignItems(ui.Center).Children(func() {
			label := "Propose smart actions"
			if p.triaging {
				label = "Thinking…"
			}
			propose := iconButton(c, pal, label, iconSparkles(), native.ButtonSecondary, p.proposeSmartActions)
			propose.Disabled(p.triaging)
			if a, ok := p.findAction("proactive-agent"); ok {
				native.Button(c, "Run Agent", native.ButtonSecondary).OnClick(func() { p.runWorkbenchAction(a) })
			}
		})
		act, ok := p.findAction(p.selectedAction)
		p.renderProactiveCards(c, pal, act, ok)
	})
}

func (p *Plugin) askView(c *ui.Context, pal native.Palette) {
	ui.Row(c).FillWidth().BorderColor(pal.Hairline).BorderWidth(1, 0, 0, 0).Padding(10, 14).Gap(12).AlignItems(ui.Center).Children(func() {
		ui.Icon(c, iconSparkles()).Width(20).Height(20).TextColor(pal.Orange)
		query, send := &p.instruction, p.ask
		key, hint := "ask", "Ask Koto…"
		spot := p.spotStage == spotInput
		if spot {
			query, send = &p.spotQuery, p.submitSelection
			key, hint = "spot:query", "Ask or search…"
		}
		box := ui.TextInputBase(c.Key(key), query).Width(0).Grow(1).Height(32).FontSize(16).TextColor(pal.Text).Placeholder(hint).OnSubmit(send)
		if spot {
			if p.spotFocus {
				box.Focus()
				p.spotFocus = false
			}
			box.OnChange(func() { p.spotHighlight = 0; p.spotScroll = true })
			box.OnShortcut(0, ui.KeyDown, func() { p.stepSelection(1) })
			box.OnShortcut(0, ui.KeyUp, func() { p.stepSelection(-1) })
		}
		sendBtn := native.Button(c, "", native.ButtonPrimary).Label("Send").Tooltip("Send").Radius(17).Padding(0).Width(34).Height(34).Center().Shrink(0).Disabled(strings.TrimSpace(*query) == "" || !spot && strings.TrimSpace(p.inputText) == "")
		sendBtn.Children(func() { ui.Icon(c, iconSend()).Width(15).Height(15).TextColor(pal.Bg) })
		sendBtn.OnClick(send)
	})
}

func (p *Plugin) exampleView(c *ui.Context, pal native.Palette) {
	ui.Row(c).FillWidth().BorderColor(pal.Hairline).BorderWidth(1, 0, 0, 0).Padding(10, 14).Gap(8).AlignItems(ui.Center).Wrap().Children(func() {
		for _, d := range []struct {
			mode            canvasMode
			label, id, text string
		}{
			{living, "Link", "local-clean-url", "https://koto.design/journal/quiet-tools?utm_source=newsletter&utm_medium=email&ref=studio&utm_campaign=launch"},
			{living, "JSON", "local-json-format", `{"app":"Koto","mode":"proactive","surfaces":["Spotlight","Magic Ink","Ghost Edit"]}`},
			{living, "Event", "calendar-event", "Sync with Linh tomorrow 3pm for 45 mins on Koto launch checklist"},
			{ink, "Checklist", "magic-checklist", "Finalize onboarding copy\nTest AX selection in Slack\nTag v0.1 release\nRecord 20s demo clip"},
			{ink, "Table", "magic-table", "Plan, Monthly, Seats\nStarter, $12, 1\nTeam, $49, 5\nScale, $199, 25"},
		} {
			if d.mode != p.mode {
				continue
			}
			native.Button(c.Key("example:"+d.id), d.label, native.ButtonGhost).Height(28).Padding(0, 10).OnClick(func() {
				old := p.inputText
				p.setSource(d.text)
				p.undoSource = old
				if d.mode == ink {
					p.previewWidget(d.id, d.label)
					return
				}
				p.refreshWorkbenchSuggestions()
				for _, s := range p.suggestions {
					if s.ActionID == d.id {
						p.runWorkbenchSuggestion(s)
						return
					}
				}
				if act, ok := p.findAction(d.id); ok {
					p.runWorkbenchAction(act)
				}
			})
		}
	})
}

// Built-in examples use the same sandbox as generated widgets without
// requiring a provider or sending the user's current selection anywhere.
func (p *Plugin) previewWidget(id, label string) {
	lines := strings.Split(p.inputText, "\n")
	var data any
	if id == "magic-table" {
		table := magicink.TableData{Columns: strings.Split(lines[0], ", ")}
		for _, row := range lines[1:] {
			table.Rows = append(table.Rows, strings.Split(row, ", "))
		}
		data = table
	} else {
		var items []magicink.ChecklistItem
		for _, line := range lines {
			items = append(items, magicink.ChecklistItem{Text: line})
		}
		data = map[string]any{"items": items}
	}
	raw, _ := json.Marshal(data)
	p.selectedAction = id
	p.activeKind = proactive.ActionMagicInk
	p.activeTitle = label
	p.outputText = string(raw)
	p.renderWorkbenchMagicInk(id, p.outputText)
}
