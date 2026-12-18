package proactive

import (
	_ "embed"
	"math"
	"strings"

	"koto/internal/contract/proactive"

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

func (p *Plugin) setSource(text string) {
	p.endSelection()
	p.cancelWorkbenchRun()
	p.resetWorkbenchOutcome()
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
	p.runWorkbenchAction(proactive.Action{
		ID:         "custom-edit",
		Name:       "Custom edit",
		Kind:       proactive.ActionAI,
		OutputMode: proactive.OutputReplace,
		Prompt:     instruction + "\nReturn only the finished text.",
	})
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
	p.refreshWorkbenchSuggestions()
	result := p.hasOutcome() && !p.viewSource
	ui.Scroll(c.Key("wb-run")).Fill().Children(func() {
		content := ui.Column(c.Key("panel-body")).FillWidth().Padding(12, 0, 0, 0)
		if p.fitPanel != nil {
			// Measure the intrinsic content inside the scroll view, including the
			// shell's 40-point drag strip and eight-point bottom inset.
			fit := p.fitPanel
			content.DrawOver(func(_ *ui.Painter, r ui.Rect) {
				fit(proactive.CompactPanelWidth, min(720, int(math.Ceil(float64(r.H)))+48))
			})
		}
		content.Children(func() {
			if result {
				p.outcomeView(c, pal)
				return
			}
			p.sourceView(c, pal)
			p.askView(c, pal)
		})
	})
}

func (p *Plugin) outcomeFooterIsText() bool {
	return !p.running && p.outputText != "" && p.outputErr == "" &&
		!p.hasCalendar && p.activeKind != proactive.ActionMagicInk
}

func (p *Plugin) outcomeView(c *ui.Context, pal native.Palette) {
	ui.Column(c).FillWidth().Padding(0, 12, 18, 12).Gap(12).Children(func() {
		p.renderOutput(c, pal)
		ui.Row(c).Gap(8).AlignItems(ui.Center).Children(func() {
			if p.running {
				iconButton(c, pal, "Stop", iconStop(), native.ButtonSecondary, p.cancelWorkbenchRun)
				return
			}
			if p.outcomeFooterIsText() {
				if p.hasExternalReplaceTarget() {
					native.Button(c, "Replace", native.ButtonPrimary).
						Tooltip("Replace in " + p.sourceAppName()).
						OnClick(p.replaceExternalSelection)
					native.Button(c, "Copy", native.ButtonSecondary).OnClick(func() {
						p.copyCanvasText(p.outputText)
					})
				} else {
					native.Button(c, "Copy", native.ButtonPrimary).OnClick(func() {
						p.copyCanvasText(p.outputText)
					})
					if p.selection.Source != "selection" {
						native.Button(c, "Replace", native.ButtonSecondary).OnClick(func() {
							old := p.inputText
							p.setSource(p.outputText)
							p.undoSource = old
						})
					}
				}
			}
			iconButton(c, pal, "Edit source", iconPen(), native.ButtonGhost, func() { p.viewSource = true })
		})
	})
}

func (p *Plugin) hasOutcome() bool {
	return p.running || p.outputText != "" || p.outputErr != "" || p.hasCalendar || p.wbWebViewHTML != ""
}

func (p *Plugin) showTab(tab workbenchTab) {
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
	if m.Item("History").Trailing("⌘2").Chosen() {
		p.showTab(tabHistory)
	}
	m.Separator()
	if p.bridge.SupportsNative() && m.Item("Scan Screen (OCR)…").Trailing("⇧⌘O").Chosen() {
		p.startScreenOCR()
	}
	if m.Item("Settings…").Chosen() {
		p.host.ShowPage(kitsettings.PageID)
	}
	if m.Item("Plugin diagnostics").Chosen() {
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
	if c.Shortcut(ui.Cmd, ui.KeyW) {
		p.host.SetHidden(true)
	} else if c.Shortcut(0, ui.KeyEscape) {
		if p.editing {
			p.closeActionEditor()
		} else {
			p.host.SetHidden(true)
		}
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
				ui.Icon(c, iconKoto()).Width(22).Height(22).TextColor(pal.Orange)
				ui.Text(c, "Koto").FontSize(16).FontWeight(650).TextColor(pal.Text)
				ui.Icon(c, iconDown()).Width(11).Height(11).TextColor(pal.Muted)
			})
		})
		if !main {
			ui.Spacer(c)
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
		iconButton(c, pal, "Hide Koto", iconClose(), native.ButtonGhost, func() { p.host.SetHidden(true) })
	})
}

func (p *Plugin) sourceView(c *ui.Context, pal native.Palette) {
	text, setSource := &p.inputText, p.setSource
	sel := p.selection
	if sel.Text != *text {
		sel = proactive.SelectionContext{Text: *text, Source: "canvas"}
	}
	primary := p.resolveInstantAction(sel, p.suggestions)
	dropdownItems := p.buildDropdownItems(p.suggestions, primary.ID, "")

	ui.Column(c).FillWidth().Padding(0, 12, 16, 12).Gap(14).Children(func() {
		if p.bridge.SupportsNative() && p.setTrigger != nil && p.setTrigger.Get() && !p.accessibilityTrusted() {
			ui.Row(c).FillWidth().Padding(8, 12).Radius(10).Gap(10).AlignItems(ui.Center).
				Background(pal.Warning.Alpha(0.12)).Border(1, pal.Warning.Alpha(0.35)).Children(func() {
				ui.Text(c, "Accessibility permission is needed for the floating selection button.").
					FontSize(12).TextColor(pal.Text).Width(0).Grow(1)
				native.Button(c, "Grant Access", native.ButtonSecondary).Height(26).OnClick(func() {
					p.invalidatePermissions()
					p.bridge.RequestAccessibility()
				})
			})
		}
		ui.Column(c).FillWidth().Padding(12, 14, 14, 14).Gap(6).Radius(14).Background(pal.Bg.Mix(pal.Text, .045)).Border(1, pal.Hairline).Children(func() {
			ui.Row(c).FillWidth().Gap(4).AlignItems(ui.Center).Children(func() {
				headerLabel := "Selected text"
				if p.selection.AppName != "" && p.selection.Text == *text {
					headerLabel = "From " + p.selection.AppName
				}
				ui.Text(c, headerLabel).FontSize(12.5).FontWeight(500).TextColor(pal.Muted).Width(0).Grow(1).SingleLine()
				if p.viewSource {
					iconButton(c, pal, "Result", iconEye(), native.ButtonGhost, func() { p.viewSource = false })
				}
				if p.undoSource != "" {
					iconButton(c, pal, "Undo", iconUndo(), native.ButtonGhost, func() { setSource(p.undoSource) })
				}
				if !p.headless && mygo.App.IsReady() {
					iconButton(c, pal, "Paste", iconPaste(), native.ButtonGhost, func() {
						if clip := mygo.Clipboard.ReadText(); strings.TrimSpace(clip) != "" {
							setSource(clip)
						}
					})
				}
				if *text != "" {
					iconButton(c, pal, "Copy", iconCopy(), native.ButtonGhost, func() { p.copyCanvasText(*text) })
					iconButton(c, pal, "Clear", iconClose(), native.ButtonGhost, func() { setSource("") })
				}
			})

			// Bound measurement for large pastes. Text beyond the visible area
			// stays available through the editor's own scrolling.
			height := float32(180)
			if len(*text) < 4096 {
				width, _ := c.Size()
				_, measured := c.MeasureText(max(1, width-72), ui.Span{Text: *text, Size: 16})
				height = max(84, min(180, measured+6))
			}
			ui.TextAreaBase(c.Key("wb-input-area"), text).FillWidth().Height(height).FontSize(16).TextColor(pal.Text).Placeholder("Select anywhere or paste text here…").OnChange(func() {
				p.undoSource = ""
				if p.selection.TargetID != 0 && *text != p.selection.Text {
					p.bridge.ReleaseTarget(p.selection.TargetID)
					p.selection = proactive.SelectionContext{}
				}
				if p.viewSource {
					p.resetWorkbenchOutcome()
				}
			})
		})

		// Split Button: [ Default Action | ▾ ]
		ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(8).Children(func() {
			ui.Row(c).Radius(10).Background(pal.Orange).Children(func() {
				c.Key("split:primary")
				mainBtn := ui.ButtonBase(c).Label(primary.Label).Height(34).Padding(0, 14).Cursor(ui.CursorPointer).Center()
				if mainBtn.Hovered() {
					mainBtn.Background(pal.Text.Alpha(0.08))
				}
				mainBtn.OnClick(func() {
					if strings.TrimSpace(*text) == "" {
						p.host.Toast(ui.Toast{Title: "Add text first"})
						return
					}
					p.runQuickAction(primary)
				})
				mainBtn.Children(func() {
					ui.Row(c).Gap(6).AlignItems(ui.Center).Children(func() {
						ui.Icon(c, actionIcon(primary.Icon)).Width(15).Height(15).TextColor(pal.Bg)
						ui.Text(c, primary.Label).FontSize(13.5).FontWeight(600).TextColor(pal.Bg)
					})
				})

				ui.Box(c).Width(1).Height(20).Shrink(0).Background(pal.Bg.Alpha(0.25))

				c.Key("split:menu")
				dropBtn := ui.ButtonBase(c).Label("More actions").Tooltip("Quick actions").Height(34).Width(32).Cursor(ui.CursorPointer).Center().
					Menu(func(m *ui.Menu) {
						for _, item := range dropdownItems {
							it := item
							if m.Item(it.Label).Chosen() {
								if strings.TrimSpace(*text) == "" {
									p.host.Toast(ui.Toast{Title: "Add text first"})
									return
								}
								p.runQuickAction(it)
							}
						}
						m.Separator()
						if m.Item("Customize Quick Actions…").Chosen() {
							p.host.ShowPage(kitsettings.PageID)
						}
					})
				if dropBtn.Hovered() {
					dropBtn.Background(pal.Text.Alpha(0.08))
				}
				dropBtn.Children(func() {
					ui.Icon(c, iconDown()).Width(13).Height(13).TextColor(pal.Bg)
				})
			})
			ui.Spacer(c)
			if p.bridge.SupportsNative() {
				iconButton(c, pal, "Scan Screen (OCR)…", iconSearch(), native.ButtonGhost, p.startScreenOCR)
			}
		})
	})
}

func (p *Plugin) askView(c *ui.Context, pal native.Palette) {
	ui.Row(c).FillWidth().BorderColor(pal.Hairline).BorderWidth(1, 0, 0, 0).Padding(10, 14).Gap(10).AlignItems(ui.Center).Children(func() {
		ui.Icon(c, iconSparkles()).Width(18).Height(18).TextColor(pal.Orange)
		ui.TextInputBase(c.Key("ask"), &p.instruction).Width(0).Grow(1).Height(30).FontSize(15).TextColor(pal.Text).Placeholder("Ask Koto…").OnSubmit(p.ask)
		sendBtn := native.Button(c, "", native.ButtonPrimary).Label("Send").Tooltip("Send").Radius(16).Padding(0).Width(32).Height(32).Center().Shrink(0).Disabled(strings.TrimSpace(p.instruction) == "" || strings.TrimSpace(p.inputText) == "")
		sendBtn.Children(func() { ui.Icon(c, iconSend()).Width(14).Height(14).TextColor(pal.Bg) })
		sendBtn.OnClick(p.ask)
	})
}
