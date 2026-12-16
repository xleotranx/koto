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

	"github.com/xleotranx/wada-kit/contract/shell"
	"github.com/xleotranx/wada-kit/kernel"
	"github.com/xleotranx/wada-kit/native"

	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/markdown"
)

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
			if hasAct {
				native.Button(c, "Run ⌘↵", native.ButtonPrimary).Height(30).OnClick(func() { p.runWorkbenchAction(act) })
			}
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

// panelOutput binds the shared result view to a single session. A global
// selection can stream independently of a draft already running in Koto.
type panelOutput struct {
	actionID, activeTitle, outputText, outputErr                      string
	activeKind                                                        proactive.ActionKind
	running, copied, hasWidget, hasCalendar, calendarSaved, canRefine bool
	elapsedMs                                                         int
	diffSpans                                                         []detect.DiffSpan
	showDiff                                                          *bool
	agentSteps                                                        []agent.ToolStep
	webView                                                           shell.WebView
	calendarDraft                                                     proactive.CalendarDraft
	calendarErr                                                       string
	confirm                                                           func()
	markdown                                                          *markdown.Options
	followupDraft                                                     *string
	refine, copy                                                      func(string)
}

func (p *Plugin) currentOutput() panelOutput {
	if p.spotStage == spotResult {
		return panelOutput{
			actionID: p.spotActionID, activeTitle: p.spotTitle, activeKind: p.spotKind,
			outputText: p.spotOutput, outputErr: p.spotErr, running: p.spotRunning, copied: p.spotCopied, elapsedMs: p.spotElapsedMs,
			diffSpans: p.spotDiffSpans, showDiff: &p.spotShowDiff, agentSteps: p.spotSteps,
			hasWidget: p.spotWebHTML != "", webView: p.spotWebView, markdown: &p.spotMarkdown,
			hasCalendar: p.spotHasCal, calendarDraft: p.spotCalDraft, calendarSaved: p.spotCalSaved, calendarErr: p.spotCalErr, confirm: p.confirmSpotlightCalendar,
			canRefine: len(p.spotHistory) > 0, followupDraft: &p.spotFollowup, refine: p.runSpotlightFollowup,
			copy: func(text string) {
				if err := p.host.Copy(text); err != nil {
					p.host.Toast(ui.Toast{Title: "Couldn’t copy text", Description: err.Error(), Type: native.ToastError})
					return
				}
				p.hideSpotlight()
			},
		}
	}
	return panelOutput{
		actionID: p.selectedAction, activeTitle: p.activeTitle, activeKind: p.activeKind,
		outputText: p.outputText, outputErr: p.outputErr, running: p.running, elapsedMs: p.elapsedMs,
		diffSpans: p.diffSpans, showDiff: &p.showDiff, agentSteps: p.agentSteps,
		hasWidget: p.wbWebViewHTML != "", webView: p.wbWebView, markdown: &p.wbMarkdownOpts,
		hasCalendar: p.hasCalendar, calendarDraft: p.calendarDraft, calendarSaved: p.calendarSaved, calendarErr: p.calendarErr, confirm: p.confirmWorkbenchCalendar,
		canRefine: len(p.conversation) > 0, followupDraft: &p.followupDraft, refine: p.runWorkbenchFollowup, copy: p.copyCanvasText,
	}
}

func (p *Plugin) renderOutput(c *ui.Context, pal native.Palette) {
	out := p.currentOutput()
	act, hasAct := p.findAction(out.actionID)
	title := out.activeTitle
	if title == "" && hasAct {
		title = act.Name
	}
	if title == "" {
		title = "Outcome"
	}
	kind := out.activeKind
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
			ui.Text(c, title).FontSize(13).FontWeight(600).TextColor(pal.Text).SingleLine().Shrink(1).MinWidth(0)
			if out.running {
				ui.Text(c, "Working…").FontSize(12).TextColor(pal.Orange)
			} else if out.copied {
				ui.Text(c, "Copied").FontSize(12).TextColor(pal.GreenBadge)
			} else if out.elapsedMs > 0 {
				ui.Text(c, fmt.Sprintf("%d ms", out.elapsedMs)).FontSize(11.5).TextColor(pal.Muted)
			}
			ui.Spacer(c)

			if !out.running && out.outputText != "" {
				if len(out.diffSpans) > 0 && kind != proactive.ActionMagicInk && !out.hasCalendar {
					c.Key("wb-diff")
					diffLabel := "Show Diff"
					if *out.showDiff {
						diffLabel = "Hide Diff"
					}
					native.Button(c, diffLabel, native.ButtonGhost).Height(26).Padding(0, 8).
						OnClick(func() { *out.showDiff = !*out.showDiff })
				}
				c.Key("wb-speak")
				native.Button(c, "Speak", native.ButtonGhost).Height(26).Padding(0, 8).
					OnClick(p.speakActive)
				c.Key("wb-copy")
				native.Button(c, "Copy", native.ButtonSecondary).Height(26).Padding(0, 10).
					OnClick(func() {
						out.copy(out.outputText)
					})
			}
		})

		if out.outputErr != "" {
			ui.Text(c, out.outputErr).FontSize(13).TextColor(pal.Danger)
			return
		}

		if len(out.agentSteps) > 0 {
			renderToolSteps(c, pal, out.agentSteps)
		}

		if kind == proactive.ActionMagicInk && out.webView != nil && out.hasWidget && !out.running {
			c.Key("wb-magicink-wv")
			out.webView.Show(c).FillWidth().Height(320)
		} else if out.hasCalendar {
			p.renderCalendarCard(c, pal, out.calendarDraft, out.calendarSaved, out.calendarErr, out.confirm)
		} else if *out.showDiff && len(out.diffSpans) > 0 {
			renderWordDiff(c, pal, out.diffSpans)
		} else if out.outputText != "" {
			th := native.MarkdownTheme(pal)
			opts := out.markdown
			opts.Theme = &th
			if out.running {
				markdown.Stream(c, out.outputText, opts)
			} else {
				markdown.View(c, out.outputText, opts)
			}
		}

		if !out.running && out.outputText != "" && out.canRefine && !out.hasCalendar {
			ui.Box(c).FillWidth().Height(1).Background(pal.Hairline)
			ui.Row(c).FillWidth().Wrap().Gap(6).AlignItems(ui.Center).Children(func() {
				for _, chip := range []string{"Shorter", "Casual", "Formal", "Bullets"} {
					c.Key("refine:" + chip)
					ch := chip
					native.Button(c, ch, native.ButtonGhost).Height(24).Padding(0, 8).OnClick(func() {
						out.refine("Make the previous output " + strings.ToLower(ch) + ".")
					})
				}
			})
			ui.Row(c).FillWidth().Gap(8).AlignItems(ui.Center).Children(func() {
				c.Key("wb-followup")
				box := native.TextBox(c, out.followupDraft, native.TextBoxOptions{}).
					Width(0).Grow(1).Placeholder("Refine outcome (e.g. 'add a total row', 'make it friendlier')…")
				box.OnSubmit(func() { out.refine(*out.followupDraft) })
				c.Key("wb-followup-send")
				native.Button(c, "Refine", native.ButtonSecondary).Height(30).Padding(0, 12).
					OnClick(func() { out.refine(*out.followupDraft) })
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
				p.setSource(e.InputText)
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
