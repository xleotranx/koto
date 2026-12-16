package proactive

import (
	"cmp"
	"context"
	"fmt"
	"slices"
	"strings"
	"time"

	"koto/internal/agent"
	"koto/internal/contract/proactive"
	"koto/internal/detect"
	"koto/internal/store"

	kitsettings "github.com/xleotranx/wada-kit/contract/settings"
	"github.com/xleotranx/wada-kit/kernel"
	"github.com/xleotranx/wada-kit/native"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/markdown"
)

func (p *Plugin) stripView(c *ui.Context) {
	pal := native.PaletteFor(c)
	onWorkbench := p.host.Page() == workbenchPageID

	ui.Row(c).Fill().AlignItems(ui.Center).Padding(0, 12).Gap(8).Children(func() {
		ui.Row(c).Gap(6).AlignItems(ui.Center).Padding(0, 6).Children(func() {
			ui.Icon(c, iconSparkles()).Width(15).Height(15).TextColor(pal.Orange)
			ui.Text(c, "Koto").FontSize(13).FontWeight(600).TextColor(pal.Text)
		})

		tabs := []struct {
			id    workbenchTab
			label string
		}{
			{tabRun, "Actions"},
			{tabRecipes, "Recipes"},
			{tabHistory, "History"},
		}
		ui.Row(c).Gap(4).AlignItems(ui.Center).Children(func() {
			for _, tb := range tabs {
				c.Key("strip:" + tb.label)
				active := onWorkbench && p.activeTab == tb.id
				b := ui.ButtonBase(c).Label(tb.label).Height(28).Padding(0, 12).Radius(8).
					Center().Cursor(ui.CursorPointer)
				if active {
					b.Background(pal.ActiveTab).Border(1, pal.Hairline)
				} else if b.Hovered() {
					b.Background(pal.Hover)
				}
				b.OnClick(func() {
					p.activeTab = tb.id
					if tb.id == tabHistory {
						p.reloadHistory()
					}
					p.host.ShowPage(workbenchPageID)
				})
				b.Children(func() {
					txt := ui.Text(c, tb.label).FontSize(12.5).TextColor(pal.Muted)
					if active {
						txt.FontWeight(600).TextColor(pal.Text)
					}
				})
			}
		})

		ui.Spacer(c)

		c.Key("strip:spotlight")
		spotBtn := native.Button(c, "Spotlight (⌘K)", native.ButtonSecondary).Height(28).Padding(0, 10)
		spotBtn.OnClick(p.triggerInAppSpotlight)

		if p.bridge.SupportsNative() {
			c.Key("strip:ocr")
			ocrBtn := ui.ButtonBase(c).Label("Scan Screen").Height(28).Padding(0, 8).Radius(8).
				Center().Cursor(ui.CursorPointer)
			if ocrBtn.Hovered() {
				ocrBtn.Background(pal.Hover)
			}
			ocrBtn.OnClick(func() { p.startScreenOCR(false) })
			ocrBtn.Children(func() {
				ui.Row(c).Gap(5).AlignItems(ui.Center).Children(func() {
					ui.Icon(c, iconCamera()).Width(14).Height(14).TextColor(pal.Muted)
					ui.Text(c, "OCR").FontSize(12).TextColor(pal.Muted)
				})
			})
		}

		c.Key("strip:settings")
		setActive := p.host.Page() == kitsettings.PageID
		setBtn := ui.ButtonBase(c).Label("Settings").Width(28).Height(28).Radius(8).
			Center().Cursor(ui.CursorPointer)
		if setActive {
			setBtn.Background(pal.ActiveTab)
		} else if setBtn.Hovered() {
			setBtn.Background(pal.Hover)
		}
		setBtn.OnClick(func() {
			if setActive {
				p.host.ShowPage(workbenchPageID)
			} else {
				p.host.ShowPage(kitsettings.PageID)
			}
		})
		setBtn.Children(func() {
			ui.Icon(c, iconSettings()).Width(15).Height(15).TextColor(pal.Muted)
		})
	})
}

func (p *Plugin) workbenchView(c *ui.Context) {
	switch p.activeTab {
	case tabRecipes:
		p.recipesView(c)
	case tabHistory:
		p.historyView(c)
	case tabRun:
		p.runView(c)
	default:
		p.runView(c)
	}
}

func (p *Plugin) runView(c *ui.Context) {
	pal := native.PaletteFor(c)
	p.refreshWorkbenchSuggestions()

	act, hasAct := p.findAction(p.selectedAction)
	if !hasAct && len(p.actions) > 0 {
		act = p.actions[0]
		p.selectedAction = act.ID
		hasAct = true
	}

	ui.Scroll(c.Key("wb-run")).Fill().Children(func() {
		ui.Column(c).FillWidth().AlignItems(ui.Center).Children(func() {
			ui.Column(c).FillWidth().MaxWidth(940).Padding(20, 28, 28, 28).Gap(16).Children(func() {
				// Input Capture Card
				ui.Column(c).FillWidth().Padding(14).Gap(10).Radius(12).
					Background(pal.DetailBg).Border(1, pal.Hairline).Children(func() {
					ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(8).Children(func() {
						ui.Text(c, "Selected or Captured Text").FontSize(12.5).FontWeight(600).TextColor(pal.Text)
						ui.Spacer(c)
						if !p.headless && mygo.App.IsReady() {
							c.Key("wb:paste")
							native.Button(c, "Paste Clipboard", native.ButtonGhost).Height(26).Padding(0, 8).OnClick(func() {
								if txt := strings.TrimSpace(mygo.Clipboard.ReadText()); txt != "" {
									p.inputText = txt
									p.lastInputHash = ""
								}
							})
						}
						if p.inputText != "" {
							c.Key("wb:propose")
							propLbl := "Propose Smart Actions (AI)"
							if p.triaging {
								propLbl = "Thinking…"
							}
							propBtn := native.Button(c, propLbl, native.ButtonSecondary).Height(26).Padding(0, 10)
							propBtn.Disabled(p.triaging)
							propBtn.OnClick(p.proposeSmartActions)

							c.Key("wb:agent")
							agentBtn := native.Button(c, "Run Agent", native.ButtonSecondary).Height(26).Padding(0, 10)
							agentBtn.Disabled(p.running)
							agentBtn.OnClick(func() {
								if agAct, ok := p.findAction("proactive-agent"); ok {
									p.runWorkbenchAction(agAct)
								}
							})

							c.Key("wb:clear")
							native.Button(c, "Clear", native.ButtonGhost).Height(26).Padding(0, 8).OnClick(func() {
								p.cancelWorkbenchRun()
								p.triageTask.Cancel()
								p.triaging = false
								p.resetWorkbenchOutcome()
								p.inputText = ""
								p.lastInputHash = ""
								p.suggestions = nil
								p.proposed = nil
								p.triageErr = ""
							})
						}
						c.Key("wb:runbtn")
						runLabel := "Run (⌘↵)"
						if p.running {
							runLabel = "Stop"
						}
						btn := native.Button(c, runLabel, native.ButtonPrimary).Height(28).Padding(0, 14)
						btn.OnClick(func() {
							if p.running {
								p.cancelWorkbenchRun()
								return
							}
							if hasAct {
								p.runWorkbenchAction(act)
							}
						})
					})

					c.Key("wb-input-area")
					native.TextBox(c, &p.inputText, native.TextBoxOptions{Multiline: true}).
						FillWidth().MinHeight(110).MaxHeight(200).
						Placeholder("Select text anywhere with " + p.hotkeyHint() + ", or paste a meeting note, URL, JSON, tasks, or draft here…")
				})

				// Empty-state Live Demos OR Proactive Action Cards
				if strings.TrimSpace(p.inputText) == "" && !p.running && p.outputText == "" && len(p.agentSteps) == 0 {
					p.renderWorkbenchDemos(c, pal)
				} else {
					p.renderProactiveCards(c, pal, act, hasAct)
				}

				// Outcome Stage
				if p.running || p.outputErr != "" || p.outputText != "" || len(p.agentSteps) > 0 || p.hasCalendar || p.wbWebViewHTML != "" {
					p.renderWorkbenchOutput(c, pal, act, hasAct)
				}
			})
		})
	})
}

func (p *Plugin) renderWorkbenchDemos(c *ui.Context, pal native.Palette) {
	type demoSpec struct {
		id       string
		badge    string
		title    string
		subtitle string
		actionID string
		sample   string
	}
	demos := []demoSpec{
		{
			id:       "cal",
			badge:    "Living Action",
			title:    "Meeting Note -> Apple Calendar",
			subtitle: "Detects date & time and prepares a 1-click Calendar event",
			actionID: "calendar-event",
			sample:   "Sync with Linh tomorrow 3pm for 45 mins on Koto launch checklist",
		},
		{
			id:       "table",
			badge:    "Magic Ink",
			title:    "Pricing Data -> Sortable Table",
			subtitle: "Turns messy numbers into an interactive sortable table + CSV",
			actionID: "magic-table",
			sample:   "Plan, Monthly, Seats\nStarter, $12, 1\nTeam, $49, 5\nScale, $199, 25",
		},
		{
			id:       "json",
			badge:    "Instant · 0ms",
			title:    "Raw JSON -> Format & Diff",
			subtitle: "Zero-latency local formatting with inline word diff",
			actionID: "local-json-format",
			sample:   `{"app":"Koto","mode":"proactive","surfaces":["Spotlight","Magic Ink","Ghost Edit"]}`,
		},
		{
			id:       "check",
			badge:    "Magic Ink",
			title:    "Notes -> Interactive Checklist",
			subtitle: "Turns plain bullets into clickable tasks with Markdown export",
			actionID: "magic-checklist",
			sample:   "Finalize onboarding copy\nTest AX selection in Slack\nTag v0.1 release\nRecord 20s demo clip",
		},
	}

	ui.Column(c).FillWidth().Gap(10).Children(func() {
		ui.Text(c, "Try a Proactive Action").FontSize(12.5).FontWeight(600).TextColor(pal.Muted)
		for rowStart := 0; rowStart < len(demos); rowStart += 2 {
			c.Key(fmt.Sprintf("demo-row:%d", rowStart))
			ui.Row(c).FillWidth().Gap(10).Children(func() {
				for _, d := range demos[rowStart:min(rowStart+2, len(demos))] {
					c.Key("demo:" + d.id)
					dc := d
					card := ui.ButtonBase(c).Label(dc.title).Width(0).Grow(1).Padding(12, 14).Radius(10).
						Background(pal.DetailBg).Border(1, pal.Hairline).Cursor(ui.CursorPointer)
					if card.Hovered() {
						card.Background(pal.Hover).BorderColor(pal.Orange)
					}
					card.OnClick(func() {
						p.inputText = dc.sample
						p.lastInputHash = ""
						p.refreshWorkbenchSuggestions()
						for _, s := range p.suggestions {
							if s.ActionID == dc.actionID {
								p.runWorkbenchSuggestion(s)
								return
							}
						}
						if act, ok := p.findAction(dc.actionID); ok {
							p.runWorkbenchAction(act)
						}
					})
					card.Children(func() {
						ui.Column(c).FillWidth().Gap(4).Children(func() {
							ui.Text(c, dc.badge).FontSize(11).FontWeight(600).TextColor(pal.Orange)
							ui.Text(c, dc.title).FontSize(13.5).FontWeight(600).TextColor(pal.Text)
							ui.Text(c, dc.subtitle).FontSize(12).TextColor(pal.Muted)
						})
					})
				}
			})
		}
	})
}

func (p *Plugin) renderProactiveCards(c *ui.Context, pal native.Palette, act proactive.Action, hasAct bool) {
	// 1. Auto-detected & AI-proposed Proactive Action Cards
	if len(p.suggestions) > 0 || len(p.proposed) > 0 || p.triageErr != "" {
		ui.Column(c).FillWidth().Gap(8).Children(func() {
			ui.Text(c, "Proactive Actions").FontSize(12).FontWeight(600).TextColor(pal.Muted)
			if p.triageErr != "" {
				ui.Text(c, p.triageErr).FontSize(12).TextColor(pal.Danger)
			}
			ui.Row(c).FillWidth().Wrap().Gap(8).Children(func() {
				for i, pa := range p.proposed {
					c.Key(fmt.Sprintf("prop:%d", i))
					paCopy := pa
					card := ui.ButtonBase(c).Label(pa.Title).Padding(8, 12).Radius(10).
						Background(pal.Raised).Border(1, pal.Orange).Cursor(ui.CursorPointer)
					if card.Hovered() {
						card.Background(pal.Hover)
					}
					card.OnClick(func() { p.runProposedAction(paCopy) })
					card.Children(func() {
						ui.Column(c).Gap(2).Children(func() {
							ui.Text(c, "AI Proposed · "+string(paCopy.Kind)).FontSize(10.5).FontWeight(600).TextColor(pal.Orange)
							ui.Text(c, paCopy.Title).FontSize(12.5).FontWeight(600).TextColor(pal.Text)
							ui.Text(c, paCopy.Subtitle).FontSize(11).TextColor(pal.Muted)
						})
					})
				}

				for i, s := range p.suggestions {
					c.Key("sug:" + s.ActionID + fmt.Sprintf(":%d", i))
					sCopy := s
					card := ui.ButtonBase(c).Label(s.Title).Padding(8, 12).Radius(10).
						Background(pal.DetailBg).Border(1, pal.Hairline).Cursor(ui.CursorPointer)
					if card.Hovered() {
						card.Background(pal.Hover).BorderColor(pal.Orange)
					}
					card.OnClick(func() { p.runWorkbenchSuggestion(sCopy) })
					card.Children(func() {
						ui.Column(c).Gap(2).Children(func() {
							badgeColor := pal.Orange
							if sCopy.Kind == proactive.ActionLocal {
								badgeColor = pal.GreenBadge
							}
							ui.Text(c, sCopy.Badge).FontSize(10.5).FontWeight(600).TextColor(badgeColor)
							ui.Text(c, sCopy.Title).FontSize(12.5).FontWeight(600).TextColor(pal.Text)
							ui.Text(c, sCopy.Subtitle).FontSize(11).TextColor(pal.Muted)
						})
					})
				}
			})
		})
	}

	// 2. Pinned Recipes + Full Catalog Picker
	ui.Row(c).FillWidth().Wrap().Gap(8).AlignItems(ui.Center).Children(func() {
		for _, a := range p.actions {
			if !a.Pinned {
				continue
			}
			c.Key("feat:" + a.ID)
			chosen := hasAct && a.ID == act.ID
			aCopy := a
			native.Choice(c, a.Name, chosen, func() {
				p.selectedAction = aCopy.ID
			})
		}

		c.Key("all-actions-select")
		names := make([]string, 0, len(p.actions))
		for _, a := range p.actions {
			names = append(names, a.Name)
		}
		selName := ""
		if hasAct {
			selName = act.Name
		}
		if len(names) > 0 {
			sel := ui.Select(c, &selName, names).Height(30)
			sel.OnChange(func() {
				for _, a := range p.actions {
					if a.Name == selName {
						p.selectedAction = a.ID
						break
					}
				}
			})
		}
	})
}

func (p *Plugin) renderWorkbenchOutput(c *ui.Context, pal native.Palette, act proactive.Action, hasAct bool) {
	title := p.activeTitle
	if title == "" && hasAct {
		title = act.Name
	}
	if title == "" {
		title = "Outcome"
	}
	kind := p.activeKind
	if kind == "" && hasAct {
		kind = act.Kind
	}

	ui.Column(c).FillWidth().Padding(16).Gap(12).Radius(12).
		Background(pal.DetailBg).Border(1, pal.Hairline).Children(func() {
		ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(8).Children(func() {
			if hasAct {
				ui.Icon(c, actionIcon(act.Icon)).Width(15).Height(15).TextColor(pal.Orange)
			} else {
				ui.Icon(c, iconSparkles()).Width(15).Height(15).TextColor(pal.Orange)
			}
			ui.Text(c, title).FontSize(13).FontWeight(600).TextColor(pal.Text)
			if p.running {
				ui.Text(c, "Working…").FontSize(12).TextColor(pal.Orange)
			} else if p.elapsedMs > 0 {
				ui.Text(c, fmt.Sprintf("%d ms", p.elapsedMs)).FontSize(11.5).TextColor(pal.Muted)
			}
			ui.Spacer(c)

			if !p.running && p.outputText != "" {
				if len(p.diffSpans) > 0 && kind != proactive.ActionMagicInk && !p.hasCalendar {
					c.Key("wb-diff")
					diffLabel := "Show Diff"
					if p.showDiff {
						diffLabel = "Hide Diff"
					}
					native.Button(c, diffLabel, native.ButtonGhost).Height(26).Padding(0, 8).
						OnClick(func() { p.showDiff = !p.showDiff })
				}
				c.Key("wb-speak")
				native.Button(c, "Speak", native.ButtonGhost).Height(26).Padding(0, 8).
					OnClick(p.speakActive)
				c.Key("wb-copy")
				native.Button(c, "Copy", native.ButtonSecondary).Height(26).Padding(0, 10).
					OnClick(func() {
						_ = p.host.Copy(p.outputText)
						p.host.Toast(ui.Toast{Title: "Copied to clipboard", Type: native.ToastSuccess})
					})
			}
		})

		if p.outputErr != "" {
			ui.Text(c, p.outputErr).FontSize(13).TextColor(pal.Danger)
			return
		}

		if len(p.agentSteps) > 0 {
			renderToolSteps(c, pal, p.agentSteps)
		}

		if kind == proactive.ActionMagicInk && p.wbWebView != nil && p.wbWebViewHTML != "" && !p.running {
			c.Key("wb-magicink-wv")
			p.wbWebView.Show(c).FillWidth().Height(320)
		} else if p.hasCalendar {
			p.renderCalendarCard(c, pal, p.calendarDraft, p.calendarSaved, p.calendarErr, p.confirmWorkbenchCalendar)
		} else if p.showDiff && len(p.diffSpans) > 0 {
			renderWordDiff(c, pal, p.diffSpans)
		} else if p.outputText != "" {
			th := native.MarkdownTheme(pal)
			opts := &p.wbMarkdownOpts
			opts.Theme = &th
			if p.running {
				markdown.Stream(c, p.outputText, opts)
			} else {
				markdown.View(c, p.outputText, opts)
			}
		}

		if !p.running && p.outputText != "" && len(p.conversation) > 0 && !p.hasCalendar {
			ui.Box(c).FillWidth().Height(1).Background(pal.Hairline)
			ui.Row(c).FillWidth().Wrap().Gap(6).AlignItems(ui.Center).Children(func() {
				for _, chip := range []string{"Shorter", "Casual", "Formal", "Bullets"} {
					c.Key("refine:" + chip)
					ch := chip
					native.Button(c, ch, native.ButtonGhost).Height(24).Padding(0, 8).OnClick(func() {
						p.runWorkbenchFollowup("Make the previous output " + strings.ToLower(ch) + ".")
					})
				}
			})
			ui.Row(c).FillWidth().Gap(8).AlignItems(ui.Center).Children(func() {
				c.Key("wb-followup")
				box := native.TextBox(c, &p.followupDraft, native.TextBoxOptions{}).
					Width(0).Grow(1).Placeholder("Refine outcome (e.g. 'add a total row', 'make it friendlier')…")
				box.OnSubmit(func() { p.runWorkbenchFollowup(p.followupDraft) })
				c.Key("wb-followup-send")
				native.Button(c, "Refine", native.ButtonSecondary).Height(30).Padding(0, 12).
					OnClick(func() { p.runWorkbenchFollowup(p.followupDraft) })
			})
		}
	})
}

func (p *Plugin) renderCalendarCard(c *ui.Context, pal native.Palette, d proactive.CalendarDraft, saved bool, errMsg string, onConfirm func()) {
	ui.Column(c).FillWidth().Padding(14).Gap(8).Radius(10).
		Background(pal.Raised).Border(1, pal.Hairline).Children(func() {
		ui.Row(c).Gap(8).AlignItems(ui.Center).Children(func() {
			ui.Icon(c, iconCalendar()).Width(16).Height(16).TextColor(pal.Orange)
			ui.Text(c, d.Title).FontSize(14).FontWeight(600).TextColor(pal.Text)
		})
		ui.Text(c, fmt.Sprintf("%s  ->  %s", d.StartISO, d.EndISO)).FontSize(12.5).TextColor(pal.Muted)
		if d.Notes != "" {
			ui.Text(c, d.Notes).FontSize(12.5).TextColor(pal.Text)
		}
		if errMsg != "" {
			ui.Text(c, errMsg).FontSize(12).TextColor(pal.Danger)
		}
		ui.Row(c).Gap(8).Children(func() {
			if saved {
				ui.Text(c, "Added to Calendar").FontSize(12.5).FontWeight(600).TextColor(pal.GreenBadge)
			} else {
				c.Key("cal-confirm")
				native.Button(c, "Add to Apple Calendar", native.ButtonPrimary).Height(30).OnClick(onConfirm)
			}
		})
	})
}

func renderWordDiff(c *ui.Context, pal native.Palette, spans []detect.DiffSpan) {
	uiSpans := make([]ui.Span, 0, len(spans))
	for _, s := range spans {
		sp := ui.Span{Text: s.Text, Size: 14, Color: pal.Text}
		switch s.Kind {
		case detect.DiffAdd:
			sp.Color = pal.DiffAdd
			sp.Background = pal.DiffAddBg
			sp.Weight = 500
		case detect.DiffDel:
			sp.Color = pal.DiffDel
			sp.Background = pal.DiffDelBg
			sp.Strikethrough = true
		case detect.DiffEqual:
		}
		uiSpans = append(uiSpans, sp)
	}
	ui.Box(c).FillWidth().Padding(10).Radius(8).Background(pal.Bg).Children(func() {
		ui.RichText(c, uiSpans...)
	})
}

func renderToolSteps(c *ui.Context, pal native.Palette, steps []agent.ToolStep) {
	ui.Row(c).FillWidth().Wrap().Gap(6).Padding(0, 0, 8, 0).Children(func() {
		for _, st := range steps {
			c.Key("step:" + st.ID)
			col := pal.Orange
			prefix := "Running "
			switch st.Status {
			case "done":
				col = pal.GreenBadge
				prefix = "Done: "
			case "error":
				col = pal.Danger
				prefix = "Error: "
			}
			ui.Box(c).Padding(4, 10).Radius(999).Background(pal.Raised).Border(1, pal.Hairline).Children(func() {
				ui.Text(c, prefix+st.Label).FontSize(11.5).FontWeight(500).TextColor(col)
			})
		}
	})
}

func (p *Plugin) recipesView(c *ui.Context) {
	pal := native.PaletteFor(c)
	ui.Row(c).Fill().MinHeight(0).Children(func() {
		ui.Column(c).Width(320).FillHeight().Shrink(0).Padding(16).Gap(10).
			BorderColor(pal.Hairline).BorderWidth(0, 1, 0, 0).Children(func() {
			ui.Row(c).FillWidth().Gap(8).AlignItems(ui.Center).Children(func() {
				ui.Text(c, "Recipes").FontSize(16).FontWeight(600).TextColor(pal.Text)
				ui.Spacer(c)
				c.Key("recipe:new")
				native.Button(c, "New", native.ButtonPrimary).Height(28).Padding(0, 12).OnClick(func() {
					p.editing = true
					p.editIsNew = true
					p.editErr = ""
					p.liveTestOut = ""
					p.liveTestErr = ""
					p.editAppBoost = ""
					p.editDraft = proactive.Action{
						ID:         fmt.Sprintf("custom-%d", time.Now().UnixMilli()),
						Name:       "New Action",
						Category:   "Custom",
						Icon:       "sparkles",
						Kind:       proactive.ActionAI,
						OutputMode: proactive.OutputReplace,
					}
				})
			})
			c.Key("recipe:search")
			native.TextBox(c, &p.recipeSearch, native.TextBoxOptions{LeadingIcon: iconSearch()}).
				FillWidth().Placeholder("Filter recipes…")

			cats := []string{"All", "Agent", "Magic Ink", "Living Action", "Ghost Edit", "Thinking", "Custom"}
			ui.Row(c).FillWidth().Wrap().Gap(4).Children(func() {
				for _, cat := range cats {
					c.Key("rcat:" + cat)
					catVal := cat
					native.Choice(c, cat, p.recipeCat == cat, func() { p.recipeCat = catVal })
				}
			})

			filtered := p.filteredRecipes()
			ui.Scroll(c.Key("recipes-scroll")).Fill().Children(func() {
				ui.Column(c).FillWidth().Gap(4).Children(func() {
					for _, a := range filtered {
						c.Key("rcard:" + a.ID)
						selected := p.editing && p.editDraft.ID == a.ID
						aCopy := a
						row := ui.ButtonBase(c).Label(a.Name).FillWidth().Padding(10, 12).Radius(8).
							Cursor(ui.CursorPointer)
						if selected {
							row.Background(pal.Selected)
						} else if row.Hovered() {
							row.Background(pal.Hover)
						}
						row.OnClick(func() {
							p.editing = true
							p.editIsNew = false
							p.editDraft = aCopy
							p.editAppBoost = strings.Join(aCopy.AppBoost, ", ")
							p.editErr = ""
							p.liveTestOut = ""
							p.liveTestErr = ""
						})
						row.Children(func() {
							ui.Row(c).FillWidth().Gap(8).AlignItems(ui.Center).Children(func() {
								ui.Icon(c, actionIcon(a.Icon)).Width(15).Height(15).TextColor(pal.Orange)
								ui.Column(c).Width(0).Grow(1).Gap(2).Children(func() {
									ui.Text(c, a.Name).FontSize(13).FontWeight(500).TextColor(pal.Text).SingleLine()
									if a.Description != "" {
										ui.Text(c, a.Description).FontSize(11.5).TextColor(pal.Muted).SingleLine()
									}
								})
							})
						})
					}
				})
			})
		})

		ui.Scroll(c.Key("recipe-editor")).Fill().Children(func() {
			if !p.editing {
				ui.Column(c).Fill().Center().Padding(32).Gap(8).Children(func() {
					ui.Text(c, "Select a recipe or create a new one").FontSize(15).FontWeight(500).TextColor(pal.Text)
					ui.Text(c, "Customize prompts with {{app}} and {{today}}, or switch Kind to Magic Ink / Living Action.").FontSize(13).TextColor(pal.Muted)
				})
				return
			}
			p.renderRecipeEditor(c, pal)
		})
	})
}

func (p *Plugin) filteredRecipes() []proactive.Action {
	q := strings.ToLower(strings.TrimSpace(p.recipeSearch))
	var out []proactive.Action
	for _, a := range p.actions {
		if p.recipeCat != "All" && !strings.EqualFold(a.Category, p.recipeCat) {
			continue
		}
		if q != "" && !strings.Contains(strings.ToLower(a.Name+" "+a.Description+" "+a.Prompt), q) {
			continue
		}
		out = append(out, a)
	}
	return out
}

func (p *Plugin) renderRecipeEditor(c *ui.Context, pal native.Palette) {
	d := &p.editDraft
	ui.Column(c).FillWidth().MaxWidth(760).Padding(24, 32).Gap(16).Children(func() {
		ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(10).Children(func() {
			title := "Edit Recipe"
			if p.editIsNew {
				title = "New Recipe"
			}
			ui.Text(c, title).FontSize(20).FontWeight(600).TextColor(pal.Text)
			ui.Spacer(c)
			if d.PresetID != "" && !p.editIsNew {
				c.Key("ed:reset")
				native.Button(c, "Reset to default", native.ButtonGhost).Height(28).OnClick(func() {
					for _, def := range DefaultActions() {
						if def.PresetID == d.PresetID {
							*d = def
							p.editAppBoost = strings.Join(def.AppBoost, ", ")
							_ = p.db.ResetPreset(def)
							p.reloadActions()
							p.host.Toast(ui.Toast{Title: "Preset restored", Type: native.ToastInfo})
							break
						}
					}
				})
			}
			if d.PresetID == "" && !p.editIsNew {
				c.Key("ed:delete")
				native.Button(c, "Delete", native.ButtonGhost).Height(28).OnClick(func() {
					_ = p.db.DeleteAction(d.ID)
					p.editing = false
					p.reloadActions()
				})
			}
		})

		ui.Column(c).FillWidth().Gap(6).Children(func() {
			ui.Text(c, "Name").FontSize(12.5).FontWeight(500).TextColor(pal.Muted)
			c.Key("ed:name")
			native.TextBox(c, &d.Name, native.TextBoxOptions{}).FillWidth()
		})

		ui.Column(c).FillWidth().Gap(6).Children(func() {
			ui.Text(c, "Description").FontSize(12.5).FontWeight(500).TextColor(pal.Muted)
			c.Key("ed:desc")
			native.TextBox(c, &d.Description, native.TextBoxOptions{}).FillWidth()
		})

		ui.Row(c).FillWidth().Gap(12).Children(func() {
			ui.Column(c).Width(0).Grow(1).Gap(6).Children(func() {
				ui.Text(c, "Kind").FontSize(12.5).FontWeight(500).TextColor(pal.Muted)
				kindStr := string(d.Kind)
				c.Key("ed:kind")
				sel := ui.Select(c, &kindStr, []string{string(proactive.ActionAgent), string(proactive.ActionAI), string(proactive.ActionMagicInk), string(proactive.ActionOS)}).FillWidth()
				sel.OnChange(func() { d.Kind = proactive.ActionKind(kindStr) })
			})
			ui.Column(c).Width(0).Grow(1).Gap(6).Children(func() {
				ui.Text(c, "Output behavior").FontSize(12.5).FontWeight(500).TextColor(pal.Muted)
				modeStr := string(d.OutputMode)
				c.Key("ed:mode")
				sel := ui.Select(c, &modeStr, []string{string(proactive.OutputShow), string(proactive.OutputReplace), string(proactive.OutputCopy)}).FillWidth()
				sel.OnChange(func() { d.OutputMode = proactive.OutputMode(modeStr) })
			})
		})

		ui.Column(c).FillWidth().Gap(6).Children(func() {
			ui.Text(c, "Prompt template").FontSize(12.5).FontWeight(500).TextColor(pal.Muted)
			c.Key("ed:prompt")
			native.TextBox(c, &d.Prompt, native.TextBoxOptions{Multiline: true}).FillWidth().MinHeight(120)
			ui.Text(c, "Variables: {{app}} active application, {{today}} current date.").FontSize(11.5).TextColor(pal.Faint)
		})

		c.Key("ed:pinned")
		native.Checkbox(c, &d.Pinned, "Pinned in Featured & Spotlight")

		ui.Column(c).FillWidth().Gap(6).Children(func() {
			ui.Text(c, "List first in apps (comma-separated, e.g. Slack, Mail)").FontSize(12.5).FontWeight(500).TextColor(pal.Muted)
			c.Key("ed:boost")
			native.TextBox(c, &p.editAppBoost, native.TextBoxOptions{}).FillWidth()
		})

		if p.editErr != "" {
			ui.Text(c, p.editErr).FontSize(12.5).TextColor(pal.Danger)
		}

		ui.Row(c).FillWidth().Gap(8).Children(func() {
			c.Key("ed:dup")
			native.Button(c, "Duplicate", native.ButtonSecondary).OnClick(func() {
				cp := *d
				cp.ID = fmt.Sprintf("custom-%d", time.Now().UnixMilli())
				cp.PresetID = ""
				cp.Name += " Copy"
				*d = cp
				p.editIsNew = true
			})
			ui.Spacer(c)
			c.Key("ed:save")
			native.Button(c, "Save Recipe", native.ButtonPrimary).OnClick(func() {
				if strings.TrimSpace(d.Name) == "" {
					p.editErr = "Name is required."
					return
				}
				var boosts []string
				for _, part := range strings.Split(p.editAppBoost, ",") {
					if t := strings.TrimSpace(part); t != "" {
						boosts = append(boosts, t)
					}
				}
				d.AppBoost = boosts
				if err := p.db.SaveAction(*d); err != nil {
					p.editErr = err.Error()
					return
				}
				p.editErr = ""
				p.editIsNew = false
				p.reloadActions()
				p.host.Toast(ui.Toast{Title: "Saved recipe", Description: d.Name, Type: native.ToastSuccess})
			})
		})

		ui.Box(c).FillWidth().Height(1).Background(pal.Hairline)
		ui.Column(c).FillWidth().Padding(14).Gap(8).Radius(10).
			Background(pal.DetailBg).Border(1, pal.Hairline).Children(func() {
			ui.Row(c).FillWidth().AlignItems(ui.Center).Children(func() {
				ui.Text(c, "Live Test").FontSize(13).FontWeight(600).TextColor(pal.Text)
				ui.Spacer(c)
				c.Key("ed:test")
				label := "Test Prompt"
				if p.liveTestRun {
					label = "Testing…"
				}
				btn := native.Button(c, label, native.ButtonSecondary).Height(26)
				btn.Disabled(p.liveTestRun)
				btn.OnClick(p.runRecipeLiveTest)
			})
			c.Key("ed:test-in")
			native.TextBox(c, &p.liveTestInput, native.TextBoxOptions{}).
				FillWidth().Placeholder("Sample text to test this recipe…")
			if p.liveTestErr != "" {
				ui.Text(c, p.liveTestErr).FontSize(12).TextColor(pal.Danger)
			} else if p.liveTestOut != "" {
				ui.Text(c, p.liveTestOut).FontSize(13).TextColor(pal.Text)
			}
		})
	})
}

func (p *Plugin) runRecipeLiveTest() {
	sample := strings.TrimSpace(p.liveTestInput)
	if sample == "" {
		sample = "Please send me the Q4 numbers by tomorrow 3pm so we can review."
	}
	p.liveTestRun = true
	p.liveTestOut = ""
	p.liveTestErr = ""
	draft := p.editDraft
	sysPrompt := BuildSystemPrompt(draft, "Koto", time.Now().Format("2006-01-02"))
	baseURL := p.setBaseURL.Get()
	model := p.setModel.Get()
	apiKey := p.effectiveAPIKey()
	client := p.llmClient
	kernel.Go(p.ctx, &p.liveTestTask, func(ctx context.Context) (string, error) {
		out, _, err := client.Stream(ctx, BuildLLMReq(baseURL, apiKey, model, BuildMessages(sysPrompt, sample, nil)), nil)
		return out, err
	}, func(out string, err error) {
		p.liveTestRun = false
		if err != nil {
			p.liveTestErr = friendlyLLMError(err)
			return
		}
		p.liveTestOut = out
	})
}

func (p *Plugin) historyView(c *ui.Context) {
	pal := native.PaletteFor(c)
	ui.Column(c).Fill().Padding(20, 28).Gap(14).Children(func() {
		ui.Row(c).FillWidth().Gap(10).AlignItems(ui.Center).Children(func() {
			c.Key("hist:search")
			qBox := native.TextBox(c, &p.histQuery, native.TextBoxOptions{LeadingIcon: iconSearch()}).
				Width(0).Grow(1).Placeholder("Search history (FTS5)…")
			qBox.OnChange(p.reloadHistory)

			c.Key("hist:filter")
			labels, ids := p.historyFilters()
			label := labels[max(0, slices.Index(ids, p.histFilter))]
			fSel := ui.Select(c, &label, labels).Height(32)
			fSel.OnChange(func() {
				p.histFilter = ids[max(0, slices.Index(labels, label))]
				p.reloadHistory()
			})

			c.Key("hist:star")
			native.Choice(c, "Starred", p.histStarred, func() {
				p.histStarred = !p.histStarred
				p.reloadHistory()
			})

			c.Key("hist:clear")
			native.Button(c, "Clear unstarred", native.ButtonGhost).Height(30).OnClick(func() {
				_ = p.db.ClearHistory(false)
				p.reloadHistory()
			})
		})

		if len(p.history) == 0 {
			ui.Column(c).Fill().Center().Gap(6).Children(func() {
				ui.Text(c, "No history yet").FontSize(15).FontWeight(500).TextColor(pal.Text)
				ui.Text(c, "Every action run in Koto or Spotlight is indexed here.").FontSize(13).TextColor(pal.Muted)
			})
			return
		}

		c.Key("hist:list")
		ui.List(c, &p.histListState, len(p.history)).Fill().Gap(8).
			ItemKey(func(i int) any { return p.history[i].ID }).
			Rows(func(row ui.ListRow) {
				p.renderHistoryRow(row.Context, pal, p.history[row.Index])
			})
	})
}

func (p *Plugin) renderHistoryRow(c *ui.Context, pal native.Palette, e store.HistoryEntry) {
	ui.Column(c).FillWidth().Padding(12, 14).Gap(6).Radius(10).
		Background(pal.DetailBg).Border(1, pal.Hairline).Children(func() {
		ui.Row(c).FillWidth().Gap(8).AlignItems(ui.Center).Children(func() {
			ui.Text(c, e.ActionName).FontSize(12.5).FontWeight(600).TextColor(pal.Orange)
			if e.SourceApp != "" {
				ui.Text(c, "· "+e.SourceApp).FontSize(11.5).TextColor(pal.Muted)
			}
			if e.ElapsedMs > 0 {
				ui.Text(c, fmt.Sprintf("· %d ms", e.ElapsedMs)).FontSize(11.5).TextColor(pal.Faint)
			}
			ui.Spacer(c)

			c.Key("hstar:" + e.ID)
			starLbl := "Star"
			if e.Starred {
				starLbl = "Starred"
			}
			native.Button(c, starLbl, native.ButtonGhost).Height(24).Padding(0, 8).OnClick(func() {
				_, _ = p.db.ToggleStar(e.ID)
				p.reloadHistory()
			})
			c.Key("hrecall:" + e.ID)
			native.Button(c, "Open", native.ButtonGhost).Height(24).Padding(0, 8).OnClick(func() {
				p.cancelWorkbenchRun()
				p.resetWorkbenchOutcome()
				p.inputText = e.InputText
				p.outputText = e.OutputText
				p.selectedAction = e.ActionID
				p.activeTitle = e.ActionName
				p.activeKind = e.Kind
				p.lastInputHash = ""
				p.activeTab = tabRun
				p.host.ShowPage(workbenchPageID)
			})
			c.Key("hcopy:" + e.ID)
			native.Button(c, "Copy", native.ButtonGhost).Height(24).Padding(0, 8).OnClick(func() {
				_ = p.host.Copy(e.OutputText)
				p.host.Toast(ui.Toast{Title: "Copied", Type: native.ToastSuccess})
			})
			c.Key("hdel:" + e.ID)
			native.Button(c, "Delete", native.ButtonGhost).Height(24).Padding(0, 8).OnClick(func() {
				_ = p.db.DeleteHistory(e.ID)
				p.reloadHistory()
			})
		})
		ui.Text(c, previewLine(e.InputText, 140)).FontSize(12).TextColor(pal.Muted).SingleLine()
		ui.Text(c, previewLine(e.OutputText, 220)).FontSize(13).TextColor(pal.Text)
	})
}

// historyFilters returns the labels of the history filter and the action ID
// behind each, starting with "All". An action goes by its name of today.
func (p *Plugin) historyFilters() (labels, ids []string) {
	actions := slices.Clone(p.histActions)
	for i, h := range actions {
		if a, ok := p.findAction(h.ID); ok {
			actions[i].Name = a.Name
		}
	}
	slices.SortFunc(actions, func(a, b store.HistoryAction) int {
		return cmp.Or(strings.Compare(a.Name, b.Name), strings.Compare(a.ID, b.ID))
	})
	labels, ids = []string{"All"}, []string{""}
	for _, a := range actions {
		label := a.Name
		for n := 2; slices.Contains(labels, label); n++ {
			label = fmt.Sprintf("%s (%d)", a.Name, n)
		}
		labels, ids = append(labels, label), append(ids, a.ID)
	}
	return labels, ids
}

func previewLine(s string, max int) string {
	one := strings.Join(strings.Fields(s), " ")
	r := []rune(one)
	if len(r) <= max {
		return one
	}
	return string(r[:max]) + "…"
}
