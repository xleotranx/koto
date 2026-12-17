package proactive

import (
	"cmp"
	"fmt"
	"slices"
	"strings"

	"koto/internal/contract/proactive"
	"koto/internal/detect"
	"koto/internal/magicink"
	"koto/internal/store"

	"github.com/xleotranx/wada-kit/contract/shell"
	"github.com/xleotranx/wada-kit/native"

	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/markdown"
)

func (p *Plugin) workbenchView(c *ui.Context) {
	switch p.activeTab {
	case tabHistory:
		p.historyView(c)
	case tabRun:
		p.runView(c)
	default:
		p.runView(c)
	}
}

// panelOutput binds the result view to the current run.
type panelOutput struct {
	actionID, activeTitle, outputText, outputErr                      string
	activeKind                                                        proactive.ActionKind
	running, copied, hasWidget, hasCalendar, calendarSaved, canRefine bool
	elapsedMs                                                         int
	diffSpans                                                         []detect.DiffSpan
	showDiff                                                          *bool
	webView                                                           shell.WebView
	calendarDraft                                                     proactive.CalendarDraft
	calendarErr                                                       string
	confirm                                                           func()
	markdown                                                          *markdown.Options
	followupDraft                                                     *string
	refine, copy                                                      func(string)
	widget, input, state, deskTarget                                  string
}

func (p *Plugin) currentOutput() panelOutput {
	return panelOutput{
		actionID: p.selectedAction, activeTitle: p.activeTitle, activeKind: p.activeKind,
		outputText: p.outputText, outputErr: p.outputErr, running: p.running, elapsedMs: p.elapsedMs,
		diffSpans: p.diffSpans, showDiff: &p.showDiff,
		hasWidget: p.wbWebViewHTML != "", webView: p.wbWebView, markdown: &p.wbMarkdownOpts,
		hasCalendar: p.hasCalendar, calendarDraft: p.calendarDraft, calendarSaved: p.calendarSaved, calendarErr: p.calendarErr, confirm: p.confirmWorkbenchCalendar,
		widget: p.wbWidget, input: p.inputText, state: p.wbState, deskTarget: p.deskTarget,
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
				status := "Working…"
				if kind == proactive.ActionMagicInk {
					status = "Building widget…"
				}
				ui.Text(c, status).FontSize(12).TextColor(pal.Orange)
			} else if out.copied {
				ui.Icon(c, iconCheck()).Width(13).Height(13).TextColor(pal.GreenBadge).Tooltip("Copied")
			} else if out.elapsedMs > 0 {
				ui.Text(c, fmt.Sprintf("%d ms", out.elapsedMs)).FontSize(11.5).TextColor(pal.Muted)
			}
			ui.Spacer(c)

			if p.openDesk != nil && !out.running && out.webView != nil && out.widget != "" {
				c.Key("wb-desktop")
				label := "Pin to Desktop"
				if slices.ContainsFunc(p.desk, func(d *deskWidget) bool { return d.ID == out.deskTarget }) {
					label = "Update on Desktop"
				}
				native.Button(c, label, native.ButtonPrimary).Height(26).OnClick(func() {
					p.pinWidget(title, out.widget, out.input, out.state, out.deskTarget, out.webView)
				})
			}
			if !out.running && out.outputText != "" {
				if len(out.diffSpans) > 0 && kind != proactive.ActionMagicInk && !out.hasCalendar {
					c.Key("wb-diff")
					diffLabel := "Show Diff"
					if *out.showDiff {
						diffLabel = "Hide Diff"
					}
					iconButton(c, pal, diffLabel, iconDiff(), native.ButtonGhost, func() { *out.showDiff = !*out.showDiff })
				}
				c.Key("wb-speak")
				iconButton(c, pal, "Speak", iconSpeak(), native.ButtonGhost, p.speakActive)
				if !p.outcomeFooterIsText() {
					c.Key("wb-copy")
					iconButton(c, pal, "Copy", iconCopy(), native.ButtonSecondary, func() {
						out.copy(out.outputText)
					})
				}
			}
		})

		if out.outputErr != "" {
			ui.Text(c, out.outputErr).FontSize(13).TextColor(pal.Danger)
			return
		}

		if kind == proactive.ActionMagicInk && out.webView != nil && out.hasWidget {
			c.Key("wb-magicink-wv")
			out.webView.Show(c).FillWidth().Height(320)
			if out.outputText != "" && out.outputText != out.widget { // the agent's words, or its rewrite
				renderMarkdown(c, pal, out)
			}
		} else if out.hasCalendar {
			p.renderCalendarCard(c, pal, out.calendarDraft, out.calendarSaved, out.calendarErr, out.confirm)
		} else if kind == proactive.ActionMagicInk {
			if !out.running && out.outputText != "" {
				ui.Text(c, "Couldn’t open the widget.").FontSize(13).TextColor(pal.Muted)
			}
		} else if *out.showDiff && len(out.diffSpans) > 0 {
			renderWordDiff(c, pal, out.diffSpans)
		} else if out.outputText != "" {
			renderMarkdown(c, pal, out)
		}

		if !out.running && out.outputText != "" && out.canRefine && !out.hasCalendar {
			ui.Box(c).FillWidth().Height(1).Background(pal.Hairline)
			ui.Row(c).FillWidth().Gap(8).AlignItems(ui.Center).Children(func() {
				c.Key("wb-followup")
				box := native.TextBox(c, out.followupDraft, native.TextBoxOptions{}).
					Width(0).Grow(1).Placeholder("Refine…")
				box.OnSubmit(func() { out.refine(*out.followupDraft) })
				c.Key("wb-followup-send")
				send := native.Button(c, "", native.ButtonSecondary).Label("Refine").Tooltip("Refine").Height(30).Width(34).Padding(0).Center().Shrink(0)
				send.Children(func() { ui.Icon(c, iconSend()).Width(15).Height(15).TextColor(pal.Text) })
				send.OnClick(func() { out.refine(*out.followupDraft) })
			})
		}
	})
}

func renderMarkdown(c *ui.Context, pal native.Palette, out panelOutput) {
	th := native.MarkdownTheme(pal)
	out.markdown.Theme = &th
	if out.running {
		markdown.Stream(c, out.outputText, out.markdown)
	} else {
		markdown.View(c, out.outputText, out.markdown)
	}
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
		ui.Row(c).Gap(8).AlignItems(ui.Center).Children(func() {
			if saved {
				ui.Icon(c, iconCheck()).Width(14).Height(14).TextColor(pal.GreenBadge)
				ui.Text(c, "Added to Calendar").FontSize(12.5).FontWeight(600).TextColor(pal.GreenBadge)
			} else {
				c.Key("cal-confirm")
				native.Button(c, "Add to Calendar", native.ButtonPrimary).Height(30).OnClick(onConfirm)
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

func (p *Plugin) historyView(c *ui.Context) {
	pal := native.PaletteFor(c)
	ui.Column(c).Fill().Padding(20, 28).Gap(14).Children(func() {
		ui.Row(c).FillWidth().Gap(10).AlignItems(ui.Center).Children(func() {
			c.Key("hist:search")
			qBox := native.TextBox(c, &p.histQuery, native.TextBoxOptions{LeadingIcon: iconSearch()}).
				Width(0).Grow(1).Placeholder("Search history…")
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
			iconButton(c, pal, "Clear unstarred", iconTrash(), native.ButtonGhost, func() {
				_ = p.db.ClearHistory(false)
				p.reloadHistory()
			})
		})

		if len(p.history) == 0 {
			ui.Column(c).Fill().Center().Children(func() {
				ui.Text(c, "No history yet").FontSize(14).TextColor(pal.Muted)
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
			ui.Spacer(c)

			c.Key("hstar:" + e.ID)
			starLbl, starIcon := "Star", iconStar()
			if e.Starred {
				starLbl, starIcon = "Starred", iconStarOn()
			}
			star := iconButton(c, pal, starLbl, starIcon, native.ButtonGhost, func() {
				_, _ = p.db.ToggleStar(e.ID)
				p.reloadHistory()
			})
			if e.Starred {
				star.TextColor(pal.Orange)
			}
			c.Key("hrecall:" + e.ID)
			iconButton(c, pal, "Open", iconExpand(), native.ButtonGhost, func() {
				p.setSource(e.InputText)
				p.outputText = e.OutputText
				p.selectedAction = e.ActionID
				p.activeTitle = e.ActionName
				p.activeKind = e.Kind
				if e.Kind == proactive.ActionMagicInk {
					act, _ := p.findAction(e.ActionID)
					widget := magicink.ExtractWidget(e.OutputText)
					if act.Kind != proactive.ActionAgent { // whose words stay with it
						p.outputText = widget
					}
					p.renderWorkbenchMagicInk(act.PresetID, widget, "")
				}
				p.lastInputHash = ""
				p.activeTab = tabRun
				p.host.ShowPage(workbenchPageID)
			})
			c.Key("hcopy:" + e.ID)
			iconButton(c, pal, "Copy", iconCopy(), native.ButtonGhost, func() {
				_ = p.host.Copy(e.OutputText)
				p.host.Toast(ui.Toast{Title: "Copied", Type: native.ToastSuccess})
			})
			c.Key("hdel:" + e.ID)
			iconButton(c, pal, "Delete", iconTrash(), native.ButtonGhost, func() {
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
