package proactive

import (
	"cmp"
	"fmt"
	"slices"
	"strings"
	"time"
	"unicode"

	"koto/internal/contract/proactive"
	"koto/internal/detect"
	"koto/internal/magicink"
	"koto/internal/platform"
	"koto/internal/store"

	"github.com/xleotranx/hako/miniapp"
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
	actionID, activeTitle, outputText, outputErr string
	activeKind                                   proactive.ActionKind
	running, hasWidget, hasCalendar, canRefine   bool
	calendarResult                               platform.CalendarResult
	elapsedMs                                    int
	diffSpans                                    []detect.DiffSpan
	showDiff                                     *bool
	webView                                      shell.WebView
	calendarDraft                                proactive.CalendarDraft
	calendarErr                                  string
	confirm                                      func()
	markdown                                     *markdown.Options
	followupDraft                                *string
	refine, copy                                 func(string)
	widget, input, state, deskTarget             string
}

func (p *Plugin) currentOutput() panelOutput {
	return panelOutput{
		actionID: p.selectedAction, activeTitle: p.activeTitle, activeKind: p.activeKind,
		outputText: p.outputText, outputErr: p.outputErr, running: p.running, elapsedMs: p.elapsedMs,
		diffSpans: p.diffSpans, showDiff: &p.showDiff,
		hasWidget: p.wbWebViewHTML != "", webView: p.wbWebView, markdown: &p.wbMarkdownOpts,
		hasCalendar: p.hasCalendar, calendarDraft: p.calendarDraft, calendarResult: p.calendarResult, calendarErr: p.calendarErr, confirm: p.confirmWorkbenchCalendar,
		widget: p.wbWidget, input: p.inputText, state: p.wbState, deskTarget: p.deskTarget,
		canRefine: len(p.conversation) > 0 || (p.wbFormat == "openui" && p.wbApp != nil && p.wbWidget != ""), followupDraft: &p.followupDraft, refine: p.runWorkbenchFollowup, copy: p.copyCanvasText,
	}
}

func (p *Plugin) outcomeHeaderMeta(out panelOutput) (title string, kind proactive.ActionKind, act proactive.Action, hasAct bool) {
	act, hasAct = p.findAction(out.actionID)
	title = out.activeTitle
	if title == "" && hasAct {
		title = act.Name
	}
	if title == "" {
		title = "Outcome"
	}
	kind = out.activeKind
	if kind == "" && hasAct {
		kind = act.Kind
	}
	return title, kind, act, hasAct
}

func (p *Plugin) renderOutcomeHeader(c *ui.Context, pal native.Palette) {
	out := p.currentOutput()
	title, kind, act, hasAct := p.outcomeHeaderMeta(out)

	ui.Row(c).FillWidth().Height(40).Shrink(0).Padding(0, 12).AlignItems(ui.Center).Gap(8).DragWindow().Children(func() {
		c.Key("wb-back")
		iconButton(c, pal, "Back", iconBack(), native.ButtonGhost, func() { p.viewSource = true })
		if hasAct {
			ui.Icon(c, actionIcon(act.Icon)).Width(14).Height(14).TextColor(pal.Orange)
		} else {
			ui.Icon(c, iconSparkles()).Width(14).Height(14).TextColor(pal.Orange)
		}
		ui.Text(c, title).FontSize(13).FontWeight(600).TextColor(pal.Text).SingleLine().Shrink(1).MinWidth(0)
		switch {
		case out.running:
			status := "Streaming…"
			if kind == proactive.ActionMagicInk {
				status = "Building widget…"
			}
			ui.Text(c, status).FontSize(11.5).TextColor(pal.Orange)
		case kind == proactive.ActionLocal && out.outputErr == "":
			ui.Box(c).Padding(1, 6).Radius(999).Background(pal.GreenBadge.Alpha(0.12)).Children(func() {
				ui.Text(c, "0 ms").FontSize(10.5).FontWeight(600).TextColor(pal.GreenBadge)
			})
		case out.elapsedMs > 0:
			ui.Text(c, formatElapsed(out.elapsedMs)).FontSize(11.5).TextColor(pal.Muted)
		}
		ui.Spacer(c)

		canOpenUI := p.wbFormat == "openui" && p.wbApp != nil && !p.wbApp.Empty()
		if p.openDesk != nil && !out.running && (canOpenUI || (out.webView != nil && out.widget != "")) {
			c.Key("wb-desktop")
			label := "Pin to Desktop"
			if slices.ContainsFunc(p.desk, func(d *deskWidget) bool { return d.ID == out.deskTarget }) {
				label = "Update on Desktop"
			}
			native.Button(c, label, native.ButtonSecondary).Height(24).OnClick(func() {
				p.pinWidget(title, out.widget, out.input, out.state, out.deskTarget, out.webView)
			})
		}
		if !out.running && out.outputText != "" && len(out.diffSpans) > 0 &&
			kind != proactive.ActionMagicInk && kind != proactive.ActionLocal && !out.hasCalendar {
			c.Key("wb-diff")
			variant := native.ButtonGhost
			if *out.showDiff {
				variant = native.ButtonSecondary
			}
			native.Button(c, "Diff", variant).Height(24).Padding(0, 8).
				Tooltip("Toggle word diff (D)").
				OnClick(func() { *out.showDiff = !*out.showDiff })
		}
	})
	ui.Box(c).FillWidth().Height(1).Shrink(0).Background(pal.Hairline)
}

func (p *Plugin) renderOutcomeBody(c *ui.Context, pal native.Palette) {
	out := p.currentOutput()
	_, kind, _, _ := p.outcomeHeaderMeta(out)

	// Direct Result Body (no nested card inside the glass sheet)
	ui.Column(c).FillWidth().Padding(16, 18).Gap(10).Children(func() {
		if p.outputNeedsKey {
			p.renderInlineKeyRecovery(c, pal)
			return
		}
		if out.outputErr != "" {
			ui.Text(c, out.outputErr).FontSize(13).TextColor(pal.Danger)
			if p.lastRunAction != nil {
				c.Key("wb-retry")
				native.Button(c, "Retry", native.ButtonSecondary).Height(28).OnClick(func() {
					p.runWorkbenchAction(*p.lastRunAction)
				})
			}
			return
		}

		if kind == proactive.ActionMagicInk && p.wbFormat == "openui" && p.wbApp != nil {
			h := min(max(p.wbAppHeight, 220), 420)
			if p.wbApp.Empty() && out.running {
				ui.Row(c).FillWidth().Padding(24, 0).Center().Gap(8).Children(func() {
					ui.Spinner(c)
					ui.Text(c, "Designing widget…").FontSize(13).TextColor(pal.Muted)
				})
			} else {
				c.Key("wb-openui")
				ui.Box(c).FillWidth().Height(h).Children(func() {
					p.wbApp.View(c, func(measured float32) {
						if measured > 0 {
							p.wbAppHeight = measured
						}
					})
				})
			}
			if p.deskTarget != "" {
				c.Key("wb-desk-data")
				ui.Column(c).FillWidth().Padding(10, 12).Gap(8).Radius(10).Background(pal.DetailBg).Border(1, pal.Hairline).Children(func() {
					ui.Text(c, "Local Data Binding").FontSize(11.5).FontWeight(600).TextColor(pal.Muted)
					ui.Row(c).FillWidth().Gap(8).AlignItems(ui.Center).Children(func() {
						c.Key("wb-desk-folder")
						native.TextBox(c, &p.deskFolderDraft, native.TextBoxOptions{}).Width(0).Grow(1).Height(28).Placeholder("Folder path (optional)")
						c.Key("wb-desk-folder-browse")
						native.Button(c, "Browse…", native.ButtonSecondary).Height(28).OnClick(func() { p.pickDeskBinding(true) })
					})
					ui.Row(c).FillWidth().Gap(8).AlignItems(ui.Center).Children(func() {
						c.Key("wb-desk-file")
						native.TextBox(c, &p.deskFileDraft, native.TextBoxOptions{}).Width(0).Grow(1).Height(28).Placeholder("CSV / TSV / JSON / MD file (optional)")
						c.Key("wb-desk-file-browse")
						native.Button(c, "Browse…", native.ButtonSecondary).Height(28).OnClick(func() { p.pickDeskBinding(false) })
					})
					ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(8).Children(func() {
						ui.Switch(c, &p.deskWatchDraft).Label("Watch for file changes")
						ui.Text(c, "Watch for file changes (every 5s)").FontSize(12).TextColor(pal.Text)
					})
				})
			}
		} else if kind == proactive.ActionMagicInk && out.webView != nil && out.hasWidget {
			c.Key("wb-magicink-wv")
			out.webView.Show(c).FillWidth().Height(300)
			if out.outputText != "" && out.outputText != out.widget { // the agent's words, or its rewrite
				renderMarkdown(c, pal, out)
			}
		} else if out.hasCalendar {
			p.renderCalendarCard(c, pal, &p.calendarDraft, out.calendarResult, out.calendarErr, out.confirm)
		} else if kind == proactive.ActionMagicInk {
			if !out.running && out.outputText != "" {
				ui.Row(c).FillWidth().Gap(10).AlignItems(ui.Center).Children(func() {
					ui.Text(c, "Couldn’t render the widget preview.").FontSize(13).TextColor(pal.Muted).Width(0).Grow(1)
					c.Key("wb-rawcopy")
					native.Button(c, "Copy raw", native.ButtonSecondary).Height(26).OnClick(func() {
						out.copy(out.outputText)
					})
				})
			}
		} else if *out.showDiff && len(out.diffSpans) > 0 {
			renderWordDiff(c, pal, out.diffSpans)
		} else if out.outputText != "" {
			renderMarkdown(c, pal, out)
		}
	})
}

func (p *Plugin) renderInlineKeyRecovery(c *ui.Context, pal native.Palette) {
	ui.Column(c).FillWidth().Gap(10).Children(func() {
		if envAPIKey() != "" {
			ui.Text(c, p.outputErr).FontSize(13).TextColor(pal.Danger)
			ui.Text(c, "Update OPENCODE_API_KEY and restart Koto.").FontSize(12.5).TextColor(pal.Muted)
			return
		}
		ui.Text(c, "Add your API key").FontSize(14).FontWeight(600).TextColor(pal.Text)
		ui.Text(c, "Stored locally in "+secretStoreName()+" for "+p.setPreset.Get()+".").FontSize(12.5).TextColor(pal.Muted)
		saveAndRetry := func() {
			p.saveDraftAPIKey()
			if strings.TrimSpace(p.effectiveAPIKey()) != "" && p.lastRunAction != nil {
				p.runWorkbenchAction(*p.lastRunAction)
			}
		}
		ui.Row(c).FillWidth().Gap(8).AlignItems(ui.Center).Children(func() {
			c.Key("wb-inline-key")
			box := native.TextBox(c, &p.apiKeyDraft, native.TextBoxOptions{}).Width(0).Grow(1).Height(30).
				Password().Placeholder("sk-…")
			box.OnSubmit(saveAndRetry)
			c.Key("wb-save-retry")
			native.Button(c, "Save & Retry", native.ButtonPrimary).Height(30).OnClick(saveAndRetry)
		})
	})
}

func formatElapsed(ms int) string {
	if ms < 1000 {
		return fmt.Sprintf("%d ms", ms)
	}
	return fmt.Sprintf("%.1f s", float64(ms)/1000)
}

func parseCalendarTimestamp(raw string) (time.Time, bool) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return time.Time{}, false
	}
	for _, layout := range []string{"2006-01-02 15:04:05", "2006-01-02 15:04", time.RFC3339} {
		if t, err := time.ParseInLocation(layout, raw, time.Local); err == nil {
			return t, true
		}
	}
	return time.Time{}, false
}

// formatCalendarRange formats start/end ISO strings into a natural human range.
func formatCalendarRange(startISO, endISO string) string {
	s, okS := parseCalendarTimestamp(startISO)
	e, okE := parseCalendarTimestamp(endISO)
	if !okS {
		if strings.TrimSpace(endISO) == "" {
			return strings.TrimSpace(startISO)
		}
		return strings.TrimSpace(startISO) + " – " + strings.TrimSpace(endISO)
	}
	if !okE {
		return s.Format("Mon, Jan 2 · 3:04 PM")
	}
	if s.Year() == e.Year() && s.YearDay() == e.YearDay() {
		if s.Format("PM") == e.Format("PM") {
			return fmt.Sprintf("%s · %s – %s", s.Format("Mon, Jan 2"), s.Format("3:04"), e.Format("3:04 PM"))
		}
		return fmt.Sprintf("%s · %s – %s", s.Format("Mon, Jan 2"), s.Format("3:04 PM"), e.Format("3:04 PM"))
	}
	return fmt.Sprintf("%s – %s", s.Format("Mon, Jan 2, 3:04 PM"), e.Format("Mon, Jan 2, 3:04 PM"))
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

func (p *Plugin) renderCalendarCard(c *ui.Context, pal native.Palette, d *proactive.CalendarDraft, result platform.CalendarResult, errMsg string, onConfirm func()) {
	saved := result == platform.CalendarAdded
	ui.Column(c).FillWidth().Gap(10).Children(func() {
		if saved {
			ui.Text(c, d.Title).FontSize(15).FontWeight(600).TextColor(pal.Text)
		} else {
			c.Key("cal-title")
			native.TextBox(c, &d.Title, native.TextBoxOptions{}).FillWidth().Height(32).Placeholder("Event title")
		}
		ui.Row(c).Gap(6).AlignItems(ui.Center).Children(func() {
			ui.Icon(c, iconCalendar()).Width(14).Height(14).TextColor(pal.Orange)
			ui.Text(c, formatCalendarRange(d.StartISO, d.EndISO)).FontSize(13).FontWeight(500).TextColor(pal.Orange)
		})
		if d.Notes != "" {
			ui.Text(c, d.Notes).FontSize(12.5).TextColor(pal.Muted)
		}
		if errMsg != "" {
			ui.Text(c, errMsg).FontSize(12).TextColor(pal.Danger)
		}
		if result == platform.CalendarImportOpened {
			ui.Text(c, calendarImportMessage).FontSize(12.5).TextColor(pal.Muted)
		}
		ui.Row(c).Gap(8).AlignItems(ui.Center).Children(func() {
			if saved {
				ui.Icon(c, iconCheck()).Width(14).Height(14).TextColor(pal.GreenBadge)
				ui.Text(c, "Added to Calendar").FontSize(12.5).FontWeight(600).TextColor(pal.GreenBadge)
			} else {
				c.Key("cal-confirm")
				native.Button(c, calendarConfirmLabel(), native.ButtonPrimary).Height(30).OnClick(onConfirm)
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
	ui.RichText(c, uiSpans...)
}

func (p *Plugin) historyView(c *ui.Context) {
	pal := native.PaletteFor(c)
	ui.Column(c).Fill().Padding(0).Gap(0).Children(func() {
		ui.Row(c).FillWidth().Height(40).Shrink(0).Padding(0, 12).Gap(8).AlignItems(ui.Center).DragWindow().Children(func() {
			c.Key("hist:back")
			iconButton(c, pal, "Back", iconBack(), native.ButtonGhost, func() { p.showTab(tabRun) })
			ui.Text(c, "History").FontSize(13.5).FontWeight(600).TextColor(pal.Text)
			ui.Spacer(c)
		})
		ui.Box(c).FillWidth().Height(1).Shrink(0).Background(pal.Hairline)

		ui.Column(c).FillWidth().Grow(1).MinHeight(0).Padding(10, 14, 14, 14).Gap(10).Children(func() {
			ui.Row(c).FillWidth().Gap(8).AlignItems(ui.Center).Children(func() {
				c.Key("hist:search")
				qBox := native.TextBox(c, &p.histQuery, native.TextBoxOptions{LeadingIcon: iconSearch()}).
					Width(0).Grow(1).Height(30).Placeholder("Search history…")
				qBox.OnChange(p.reloadHistoryList)

				c.Key("hist:star")
				native.Choice(c, "Starred", p.histStarred, func() {
					p.histStarred = !p.histStarred
					p.reloadHistoryList()
				})

				c.Key("hist:clear")
				iconButton(c, pal, "Clear unstarred", iconTrash(), native.ButtonGhost, func() {
					_ = p.db.ClearHistory(false)
					p.reloadHistory()
				})
			})

			if len(p.histActions) > 1 {
				ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(8).Children(func() {
					c.Key("hist:filter")
					labels, ids := p.historyFilters()
					label := labels[max(0, slices.Index(ids, p.histFilter))]
					fSel := ui.Select(c, &label, labels).Height(28)
					fSel.OnChange(func() {
						p.histFilter = ids[max(0, slices.Index(labels, label))]
						p.reloadHistoryList()
					})
					ui.Spacer(c)
				})
			}

			if len(p.history) == 0 {
				ui.Column(c).Fill().Center().Gap(4).Children(func() {
					ui.Text(c, "No recent runs yet").FontSize(13.5).FontWeight(500).TextColor(pal.Text)
					ui.Text(c, "Actions you run will appear here.").FontSize(12).TextColor(pal.Muted)
				})
				return
			}

			c.Key("hist:list")
			ui.List(c, &p.histListState, len(p.history)).Fill().Gap(6).
				ItemKey(func(i int) any { return p.history[i].ID }).
				Rows(func(row ui.ListRow) {
					p.renderHistoryRow(row.Context, pal, p.history[row.Index])
				})
		})
	})
}

func (p *Plugin) renderHistoryRow(c *ui.Context, pal native.Palette, e store.HistoryEntry) {
	row := ui.Column(c).FillWidth().Padding(9, 10).Gap(4).Radius(9)
	if row.Hovered() {
		row.Background(pal.Hover)
	}
	row.Children(func() {
		ui.Row(c).FillWidth().Gap(6).AlignItems(ui.Center).Children(func() {
			ui.Text(c, e.ActionName).FontSize(12).FontWeight(600).TextColor(pal.Orange)
			if e.SourceApp != "" {
				ui.Text(c, "· "+e.SourceApp).FontSize(11).TextColor(pal.Muted)
			}
			ui.Spacer(c)

			c.Key("hstar:" + e.ID)
			starLbl, starIcon := "Star", iconStar()
			if e.Starred {
				starLbl, starIcon = "Starred", iconStarOn()
			}
			star := iconButton(c, pal, starLbl, starIcon, native.ButtonGhost, func() {
				_, _ = p.db.ToggleStar(e.ID)
				p.reloadHistoryList()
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
					if isOpenUISource(e.OutputText) {
						p.wbFormat = "openui"
						p.wbWidget = e.OutputText
						p.wbState = ""
						p.wbAppHeight = 0
						p.wbApp = miniapp.New(p.newWorkbenchHost(), nil)
						p.wbApp.SetProgram(e.OutputText, false)
						if title := p.wbApp.Title(); title != "" {
							p.activeTitle = title
						}
					} else {
						widget := magicink.ExtractWidget(e.OutputText)
						if act.Kind != proactive.ActionAgent { // whose words stay with it
							p.outputText = widget
						}
						p.renderWorkbenchMagicInk(act.PresetID, widget, "")
					}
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
		ui.Text(c, previewLine(e.OutputText, 160)).FontSize(12.5).TextColor(pal.Text)
		ui.Text(c, previewLine(e.InputText, 100)).FontSize(11.5).TextColor(pal.Muted).SingleLine()
	})
}

// historyFilters returns the labels of the history filter and the action ID
// behind each, starting with "All". An action goes by its name of today.
func (p *Plugin) historyFilters() (labels, ids []string) {
	if !p.histFiltersDirty && p.histFiltersActionsRev == p.actionsRev && len(p.histFilterLabels) > 0 {
		return p.histFilterLabels, p.histFilterIDs
	}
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
	p.histFilterLabels = labels
	p.histFilterIDs = ids
	p.histFiltersDirty = false
	p.histFiltersActionsRev = p.actionsRev
	return labels, ids
}

// previewLine collapses whitespace and returns at most max runes in O(max) time
// without scanning or allocating the entire input string.
func previewLine(s string, max int) string {
	if max <= 0 || s == "" {
		return ""
	}
	var b strings.Builder
	b.Grow(min(len(s), max*2+4))
	runes := 0
	inSpace := true // trims leading whitespace
	needSpace := false
	truncated := false
	for _, r := range s {
		if unicode.IsSpace(r) {
			if !inSpace {
				inSpace = true
				needSpace = true
			}
			continue
		}
		if runes >= max {
			truncated = true
			break
		}
		if needSpace {
			b.WriteByte(' ')
			runes++
			needSpace = false
			if runes >= max {
				truncated = true
				break
			}
		}
		b.WriteRune(r)
		runes++
		inSpace = false
	}
	if truncated {
		b.WriteString("…")
	}
	return b.String()
}
