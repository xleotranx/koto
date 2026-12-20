package proactive

import (
	_ "embed"
	"fmt"
	"math"
	"strings"

	"koto/internal/contract/proactive"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
	kitsettings "github.com/xleotranx/wada-kit/contract/settings"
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
	p.editingSource = false
	p.pickerIdx = 0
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
	ui.Column(c.Key("panel-body")).Fill().Children(func() {
		if result {
			p.outcomeView(c, pal)
			return
		}
		ui.Scroll(c.Key("wb-src-scroll")).Fill().Children(func() {
			inner := ui.Column(c.Key("src-body-measure")).FillWidth()
			if p.fitPanel != nil {
				fit := p.fitPanel
				inner.DrawOver(func(_ *ui.Painter, r ui.Rect) {
					fit(proactive.CompactPanelWidth, min(540, max(160, int(math.Ceil(float64(r.H)))+1)))
				})
			}
			inner.Children(func() {
				p.sourceView(c, pal)
			})
		})
	})
}

func (p *Plugin) outcomeFooterIsText() bool {
	return !p.running && p.outputText != "" && p.outputErr == "" &&
		!p.hasCalendar && p.activeKind != proactive.ActionMagicInk
}

func (p *Plugin) applyOutcomePrimary() {
	if p.running || p.outputNeedsKey {
		return
	}
	if p.hasCalendar {
		p.confirmWorkbenchCalendar()
		return
	}
	if p.outcomeFooterIsText() {
		if p.hasExternalReplaceTarget() {
			p.replaceExternalSelection()
			return
		}
		p.copyCanvasText(p.outputText)
		return
	}
	if p.outputText != "" && p.activeKind != proactive.ActionMagicInk {
		p.copyCanvasText(p.outputText)
	}
}

func (p *Plugin) outcomeView(c *ui.Context, pal native.Palette) {
	showBottom := !p.outputNeedsKey && (!p.hasCalendar || p.running)
	ui.Column(c).Fill().Children(func() {
		p.renderOutcomeHeader(c, pal)

		ui.Scroll(c.Key("wb-out-scroll")).FillWidth().Grow(1).MinHeight(0).Children(func() {
			body := ui.Column(c.Key("out-body-measure")).FillWidth()
			if p.fitPanel != nil {
				fit := p.fitPanel
				overhead := 41
				if showBottom {
					overhead = 88
				}
				body.DrawOver(func(_ *ui.Painter, r ui.Rect) {
					fit(proactive.CompactPanelWidth, min(560, max(200, int(math.Ceil(float64(r.H)))+overhead+1)))
				})
			}
			body.Children(func() {
				p.renderOutcomeBody(c, pal)
			})
		})

		if !showBottom {
			return
		}

		ui.Box(c).FillWidth().Height(1).Shrink(0).Background(pal.Hairline)
		followFocused := false
		ui.Row(c).FillWidth().Height(46).Shrink(0).Padding(0, 12).Gap(8).AlignItems(ui.Center).Children(func() {
			if p.running {
				ui.Spacer(c)
				iconButton(c, pal, "Stop", iconStop(), native.ButtonSecondary, p.cancelWorkbenchRun)
				return
			}
			canRefine := len(p.conversation) > 0 || (p.wbFormat == "openui" && p.wbApp != nil && p.wbWidget != "")
			if canRefine && p.outputErr == "" {
				c.Key("wb-followup")
				followInput := ui.TextInputBase(c, &p.followupDraft).
					Width(0).Grow(1).Height(28).FontSize(13).TextColor(pal.Text).
					Placeholder("Refine… (press R)")
				if p.focusRefine {
					followInput.AutoFocus()
					p.focusRefine = false
				}
				followInput.OnSubmit(func() { p.runWorkbenchFollowup(p.followupDraft) })
				followFocused = followInput.Focused()
			} else {
				ui.Spacer(c)
			}

			if p.outcomeFooterIsText() {
				if p.hasExternalReplaceTarget() {
					c.Key("out:copy")
					native.Button(c, "Copy", native.ButtonGhost).Height(28).OnClick(func() {
						p.copyCanvasText(p.outputText)
					})
					c.Key("out:replace")
					native.Button(c, "Replace", native.ButtonPrimary).Height(28).
						Tooltip("Replace in " + p.sourceAppName()).
						OnClick(p.replaceExternalSelection)
				} else {
					if p.selection.Source != "selection" {
						c.Key("out:replace")
						native.Button(c, "Replace", native.ButtonGhost).Height(28).OnClick(func() {
							old := p.inputText
							p.setSource(p.outputText)
							p.undoSource = old
						})
					}
					c.Key("out:copy")
					native.Button(c, "Copy", native.ButtonPrimary).Height(28).OnClick(func() {
						p.copyCanvasText(p.outputText)
					})
				}
			} else if p.outputText != "" && p.activeKind != proactive.ActionMagicInk {
				c.Key("out:copy")
				native.Button(c, "Copy", native.ButtonPrimary).Height(28).OnClick(func() {
					p.copyCanvasText(p.outputText)
				})
			}
		})

		if !p.running && !followFocused {
			if c.Shortcut(0, ui.KeyD) && len(p.diffSpans) > 0 && p.activeKind != proactive.ActionMagicInk && p.activeKind != proactive.ActionLocal {
				p.showDiff = !p.showDiff
			} else if c.Shortcut(0, ui.KeyR) && (len(p.conversation) > 0 || (p.wbFormat == "openui" && p.wbApp != nil && p.wbWidget != "")) && p.outputErr == "" {
				p.focusRefine = true
			} else if c.Shortcut(0, ui.KeyEnter) {
				p.applyOutcomePrimary()
			}
		}
	})
}

func (p *Plugin) hasOutcome() bool {
	return p.running || p.outputText != "" || p.outputErr != "" || p.hasCalendar || p.wbWebViewHTML != "" || p.wbApp != nil
}

func (p *Plugin) showTab(tab workbenchTab) {
	p.activeTab = tab
	if tab == tabHistory && (p.historyDirty || !p.historyLoaded) {
		p.reloadHistory()
	}
	p.host.ShowPage(workbenchPageID)
	p.host.SetHidden(false)
}

// stripView handles window shortcuts and renders the header on Settings.
// The popup page clips the shell header away and owns its own chrome.
func (p *Plugin) stripView(c *ui.Context) {
	pal := native.PaletteFor(c)
	page := p.host.Page()
	main := page == workbenchPageID && p.activeTab == tabRun
	if c.Shortcut(ui.Cmd, ui.KeyW) {
		p.host.SetHidden(true)
	} else if c.Shortcut(0, ui.KeyEscape) {
		switch {
		case p.editing:
			p.closeActionEditor()
		case !main:
			p.showTab(tabRun)
		case p.hasOutcome() && !p.viewSource:
			p.viewSource = true
		default:
			p.host.SetHidden(true)
		}
	}
	if page != workbenchPageID && p.fitPanel != nil {
		p.fitPanel(proactive.PanelWidth, 620)
	} else if page == workbenchPageID && p.activeTab == tabHistory && p.fitPanel != nil {
		p.fitPanel(proactive.CompactPanelWidth, 520)
	}
	if page == workbenchPageID {
		return
	}
	ui.Row(c).Fill().Gap(6).AlignItems(ui.Center).Children(func() {
		c.Key("strip:back")
		back := native.Button(c, "", native.ButtonGhost).Label("Back").Tooltip("Back to Koto (Esc)").Height(28).Padding(0, 8).Center().Shrink(0)
		back.Children(func() {
			ui.Row(c).Gap(4).AlignItems(ui.Center).Children(func() {
				ui.Icon(c, iconBack()).Width(14).Height(14).TextColor(pal.Text)
				ui.Text(c, "Back").FontSize(12.5).FontWeight(500).TextColor(pal.Text)
			})
		})
		back.OnClick(func() { p.showTab(tabRun) })

		ui.Text(c, "Settings").FontSize(13).FontWeight(600).TextColor(pal.Muted)
		ui.Spacer(c)
	})
}

func (p *Plugin) sourceView(c *ui.Context, pal native.Palette) {
	text, setSource := &p.inputText, p.setSource
	hasText := strings.TrimSpace(*text) != ""
	sel := p.selection
	if sel.Text != *text {
		sel = proactive.SelectionContext{Text: *text, Source: "canvas"}
	}
	items := p.pickerActions(sel, p.suggestions, p.instruction)
	if p.pickerIdx >= len(items) {
		p.pickerIdx = max(0, len(items)-1)
	}

	ui.Column(c).FillWidth().Padding(0).Gap(0).Children(func() {
		if needsOSPermissions() && p.bridge.SupportsNative() && p.setTrigger != nil && p.setTrigger.Get() && !p.accessibilityTrusted() {
			ui.Box(c).FillWidth().Padding(8, 12, 0, 12).Children(func() {
				ui.Row(c).FillWidth().Padding(8, 10).Radius(10).Gap(10).AlignItems(ui.Center).
					Background(pal.Warning.Alpha(0.12)).Border(1, pal.Warning.Alpha(0.35)).Children(func() {
					ui.Text(c, "Accessibility permission is needed for the floating selection pill.").
						FontSize(12).TextColor(pal.Text).Width(0).Grow(1)
					native.Button(c, "Grant Access", native.ButtonSecondary).Height(26).OnClick(func() {
						p.invalidatePermissions()
						p.bridge.RequestAccessibility()
					})
				})
			})
		}

		if hasText {
			p.renderContextStrip(c, pal, text, setSource)
		}

		// ONE Unified Command Input (flush on glass sheet)
		ui.Row(c).FillWidth().Padding(10, 14).Gap(10).AlignItems(ui.Center).Children(func() {
			ui.Icon(c, iconKoto()).Width(16).Height(16).Shrink(0).TextColor(pal.Orange)
			placeholder := "Paste text, type, or ask Koto…"
			if hasText {
				placeholder = "Ask Koto or choose an action…"
			}
			inp := ui.TextInputBase(c.Key("ask"), &p.instruction).
				Width(0).Grow(1).Height(28).FontSize(14.5).TextColor(pal.Text).
				Placeholder(placeholder)
			if !p.editingSource {
				inp.AutoFocus()
			}
			inp.OnChange(func() { p.pickerIdx = 0 })
			inp.OnTextKey(func(k ui.TextKey) bool {
				if len(items) == 0 || !hasText {
					return false
				}
				if k.Key == ui.KeyDown {
					p.pickerIdx = (p.pickerIdx + 1) % len(items)
					return true
				}
				if k.Key == ui.KeyUp {
					p.pickerIdx = (p.pickerIdx - 1 + len(items)) % len(items)
					return true
				}
				return false
			})
			inp.OnSubmit(func() {
				if !hasText {
					if q := strings.TrimSpace(p.instruction); q != "" {
						setSource(q)
					}
					return
				}
				if len(items) == 0 {
					return
				}
				chosen := items[min(max(0, p.pickerIdx), len(items)-1)]
				p.runPickerChoice(chosen)
			})

			if !hasText {
				if !p.headless && mygo.App.IsReady() {
					c.Key("cold:paste")
					iconButton(c, pal, "Paste", iconPaste(), native.ButtonGhost, func() {
						if clip := mygo.Clipboard.ReadText(); strings.TrimSpace(clip) != "" {
							setSource(clip)
						}
					})
				}
				if p.bridge.SupportsNative() {
					c.Key("cold:ocr")
					iconButton(c, pal, "Scan Screen (OCR)…", iconScan(), native.ButtonGhost, p.startScreenOCR)
				}
			}
		})
		ui.Box(c).FillWidth().Height(1).Background(pal.Hairline)

		if !hasText && strings.TrimSpace(p.instruction) == "" {
			p.renderColdStarters(c, pal, setSource)
		} else if hasText {
			ui.Box(c).FillWidth().Padding(6).Children(func() {
				p.renderActionPickerList(c, pal, items)
			})
			if p.instruction == "" && !p.editingSource {
				for idx, key := range []ui.Key{ui.Key1, ui.Key2, ui.Key3, ui.Key4, ui.Key5} {
					if idx < len(items) && c.Shortcut(0, key) {
						p.runPickerChoice(items[idx])
						break
					}
				}
			}
		}

		// Whisper Footer
		ui.Box(c).FillWidth().Height(1).Background(pal.Hairline)
		ui.Row(c).FillWidth().Height(32).Padding(0, 12).Gap(4).AlignItems(ui.Center).DragWindow().Children(func() {
			hint := "↵ Continue  ·  Esc"
			if hasText {
				hint = "↵ Run  ·  ↑↓ Move  ·  1–5  ·  Esc"
			}
			ui.Text(c, hint).FontSize(11).TextColor(pal.Faint)
			ui.Spacer(c)

			c.Key("footer:history")
			hBtn := ui.ButtonBase(c).Label("History").Tooltip(historyShortcutTooltip()).Height(22).Padding(0, 6).Radius(6).Cursor(ui.CursorPointer)
			if hBtn.Hovered() {
				hBtn.Background(pal.Hover)
			}
			hBtn.OnClick(func() { p.showTab(tabHistory) })
			hBtn.Children(func() {
				ui.Row(c).Gap(4).AlignItems(ui.Center).Children(func() {
					ui.Icon(c, iconHistory()).Width(12).Height(12).TextColor(pal.Muted)
					ui.Text(c, "History").FontSize(11).TextColor(pal.Muted)
				})
			})

			c.Key("footer:settings")
			iconButton(c, pal, "Settings", iconSettings(), native.ButtonGhost, func() { p.host.ShowPage(kitsettings.PageID) })
		})
	})
}

func (p *Plugin) runPickerChoice(chosen quickAction) {
	if chosen.ID == "custom-ask" {
		p.ask()
		return
	}
	p.instruction = ""
	p.runQuickAction(chosen)
}

func (p *Plugin) renderContextStrip(c *ui.Context, pal native.Palette, text *string, setSource func(string)) {
	ui.Column(c).FillWidth().Padding(9, 14, 8, 14).Gap(6).Children(func() {
		ui.Row(c).FillWidth().Gap(8).AlignItems(ui.Center).DragWindow().Children(func() {
			srcLabel := "Source"
			if p.selection.AppName != "" && p.selection.Text == *text {
				srcLabel = p.selection.AppName
			}
			if p.hasExternalReplaceTarget() {
				srcLabel += " · Editable"
			}
			ui.Text(c, srcLabel).FontSize(11).FontWeight(600).TextColor(pal.Orange).Shrink(0)

			c.Key("ctx:preview")
			prev := ui.ButtonBase(c).Label("Toggle source editor").Width(0).Grow(1).Height(22).Padding(0, 4).Radius(5).Cursor(ui.CursorPointer)
			if prev.Hovered() {
				prev.Background(pal.Hover)
			}
			prev.OnClick(func() { p.editingSource = !p.editingSource })
			prev.Children(func() {
				ui.Text(c, previewLine(*text, 52)).FontSize(12).TextColor(pal.Muted).SingleLine().FillWidth()
			})

			if p.viewSource && p.hasOutcome() {
				c.Key("ctx:result")
				iconButton(c, pal, "Result", iconEye(), native.ButtonGhost, func() { p.viewSource = false })
			}
			if p.undoSource != "" {
				c.Key("ctx:undo")
				iconButton(c, pal, "Undo", iconUndo(), native.ButtonGhost, func() { setSource(p.undoSource) })
			}
			editLbl := "Edit"
			if p.editingSource {
				editLbl = "Done"
			}
			c.Key("ctx:edit")
			native.Button(c, editLbl, native.ButtonGhost).Height(22).Padding(0, 6).OnClick(func() {
				p.editingSource = !p.editingSource
			})
			c.Key("ctx:clear")
			iconButton(c, pal, "Clear", iconClose(), native.ButtonGhost, func() { setSource("") })
		})

		if p.editingSource {
			ui.Column(c).FillWidth().Gap(6).Children(func() {
				ui.TextAreaBase(c.Key("wb-input-area"), text).FillWidth().Height(96).
					Padding(8).Radius(8).Background(pal.DetailBg).Border(1, pal.Hairline).
					FontSize(13).TextColor(pal.Text).Placeholder("Select anywhere or paste text here…").
					OnChange(func() {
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
		}
	})
	ui.Box(c).FillWidth().Height(1).Background(pal.Hairline)
}

func (p *Plugin) renderColdStarters(c *ui.Context, pal native.Palette, setSource func(string)) {
	ui.Column(c).FillWidth().Gap(8).Padding(12, 14, 14, 14).Children(func() {
		ui.Text(c, "Try with one click").FontSize(11).FontWeight(500).TextColor(pal.Faint)
		ui.Row(c).FillWidth().Wrap().Gap(6).Children(func() {
			starters := []struct {
				label, sample string
			}{
				{"Improve a draft", "We basically wanted to let everyone know that the Koto beta is going to be ready next week, and we think it will help people save a bunch of time."},
				{"Format messy JSON", `{"service":"koto","status":"ok","latency_ms":0,"features":["ghost_edit","living_actions","magic_ink"]}`},
				{"Make a checklist", "Review Koto minimal UI\nVerify 0ms JSON and Clean Link\nPolish dark mode contrast\nShip release"},
			}
			for i, st := range starters {
				sample := st.sample
				c.Key(fmt.Sprintf("starter:%d", i))
				native.Button(c, st.label, native.ButtonSecondary).Height(28).Radius(999).OnClick(func() {
					setSource(sample)
				})
			}
		})
	})
}

func (p *Plugin) renderActionPickerList(c *ui.Context, pal native.Palette, items []quickAction) {
	ui.Column(c).FillWidth().Gap(2).Children(func() {
		for idx, item := range items {
			it := item
			i := idx
			c.Key("pick:" + it.ID)
			btn := ui.ButtonBase(c).Label(it.Label).FillWidth().Height(36).Padding(0, 10).Radius(9).Cursor(ui.CursorPointer)
			active := i == p.pickerIdx || btn.Hovered()
			if active {
				btn.Background(pal.Hover)
			}
			btn.OnClick(func() { p.runPickerChoice(it) })
			btn.Children(func() {
				ui.Row(c).FillWidth().Gap(8).AlignItems(ui.Center).Children(func() {
					icoColor := pal.Muted
					if active || it.IsAI || it.Suggestion != nil {
						icoColor = pal.Orange
					}
					ui.Icon(c, actionIcon(it.Icon)).Width(14).Height(14).Shrink(0).TextColor(icoColor)
					ui.Text(c, it.Label).FontSize(13).FontWeight(500).TextColor(pal.Text).SingleLine().Shrink(0)

					sub := ""
					if it.Suggestion != nil {
						sub = it.Suggestion.Subtitle
					} else if it.Action != nil {
						sub = it.Action.Description
					}
					if sub != "" {
						ui.Text(c, previewLine(sub, 44)).FontSize(11.5).TextColor(pal.Faint).Width(0).Grow(1).SingleLine()
					} else {
						ui.Spacer(c)
					}

					if it.Suggestion != nil && it.Suggestion.Kind == proactive.ActionLocal {
						ui.Box(c).Padding(2, 6).Radius(999).Background(pal.GreenBadge.Alpha(0.12)).Children(func() {
							ui.Text(c, "0 ms").FontSize(10.5).FontWeight(600).TextColor(pal.GreenBadge)
						})
					} else if it.IsAI {
						ui.Text(c, "AI").FontSize(10.5).FontWeight(600).TextColor(pal.Orange)
					}

					hint := fmt.Sprintf("%d", i+1)
					if i == p.pickerIdx {
						hint = "↵"
					}
					ui.Box(c).Padding(1, 5).Radius(5).Background(pal.DetailBg).Border(1, pal.Hairline).Children(func() {
						ui.Text(c, hint).FontSize(10.5).FontWeight(500).TextColor(pal.Muted)
					})
				})
			})
		}
	})
}
