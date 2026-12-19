package proactive

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"time"

	"koto/internal/contract/proactive"
	"koto/internal/llm"

	"github.com/xleotranx/wada-kit/kernel"
	"github.com/xleotranx/wada-kit/native"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
)

const (
	settingsGap   = 20
	fieldGap      = 8
	controlHeight = 30
)

func settingsLabel(c *ui.Context, pal native.Palette, label string) ui.Element {
	return ui.Text(c, label).FontSize(12).FontWeight(500).TextColor(pal.Muted)
}

func settingsSwitch(c *ui.Context, pal native.Palette, on *bool, label string, change func()) {
	ui.Row(c).FillWidth().Height(controlHeight).AlignItems(ui.Center).Gap(fieldGap).Children(func() {
		ui.Switch(c, on).Label(label).OnChange(change)
		ui.Text(c, label).FontSize(13).TextColor(pal.Text)
	})
}

func settingsPermissionRow(c *ui.Context, pal native.Palette, key, name, desc string, granted bool, btnLabel string, on func()) {
	status, col := "Not granted", pal.Warning
	variant := native.ButtonPrimary
	if granted {
		status, col = "Granted", pal.GreenBadge
		variant = native.ButtonSecondary
	}
	ui.Row(c.Key(key)).FillWidth().Padding(10, 12).Radius(10).Gap(10).AlignItems(ui.Center).
		Background(pal.DetailBg).Border(1, pal.Hairline).Children(func() {
		ui.Column(c).Width(0).Grow(1).Gap(2).Children(func() {
			ui.Row(c).Gap(8).AlignItems(ui.Center).Children(func() {
				ui.Text(c, name).FontSize(13).FontWeight(600).TextColor(pal.Text)
				ui.Box(c).Padding(2, 7).Radius(6).Background(col.Alpha(0.14)).Children(func() {
					ui.Text(c, status).FontSize(11).FontWeight(600).TextColor(col)
				})
			})
			ui.Text(c, desc).FontSize(12).TextColor(pal.Muted)
		})
		c.Key(key + ":btn")
		native.Button(c, btnLabel, variant).Height(28).OnClick(on)
	})
}

func (p *Plugin) moveAction(idx, delta int) {
	next := idx + delta
	if idx < 0 || idx >= len(p.actions) || next < 0 || next >= len(p.actions) {
		return
	}
	ids := make([]string, len(p.actions))
	for i, a := range p.actions {
		ids[i] = a.ID
	}
	ids[idx], ids[next] = ids[next], ids[idx]
	if err := p.db.ReorderActions(ids); err != nil {
		p.host.Toast(ui.Toast{Title: "Couldn't reorder actions", Description: err.Error(), Type: native.ToastError})
		return
	}
	p.reloadActions()
}

func actionPickerOptions(actions []proactive.Action, curID string) (labels, ids []string, curLabel string) {
	labels = make([]string, 0, len(actions))
	ids = make([]string, 0, len(actions))
	for _, a := range actions {
		label := a.Name
		for n := 2; slices.Contains(labels, label); n++ {
			label = fmt.Sprintf("%s (%d)", a.Name, n)
		}
		labels = append(labels, label)
		ids = append(ids, a.ID)
		if a.ID == curID {
			curLabel = label
		}
	}
	if curLabel == "" && len(labels) > 0 {
		curLabel = labels[0]
	}
	return labels, ids, curLabel
}

func (p *Plugin) actionDefaultPicker(c *ui.Context, pal native.Palette, key, label string, setting *kernel.Setting[string]) {
	ui.Column(c).Width(0).Grow(1).Gap(fieldGap).Children(func() {
		settingsLabel(c, pal, label)
		curID := ""
		if setting != nil {
			curID = setting.Get()
		}
		labels, ids, curName := actionPickerOptions(p.actions, curID)
		if len(labels) > 0 {
			c.Key(key)
			sel := ui.Select(c, &curName, labels).FillWidth().Height(controlHeight)
			sel.OnChange(func() {
				if idx := slices.Index(labels, curName); idx >= 0 && setting != nil {
					_ = setting.Set(ids[idx])
				}
			})
		}
	})
}

func (p *Plugin) resetLiveTest() {
	p.liveTestTask.Cancel()
	p.liveTestRun = false
	p.liveTestOut = ""
	p.liveTestErr = ""
}

func (p *Plugin) closeActionEditor() {
	p.resetLiveTest()
	p.editErr = ""
	p.editing = false
}

func actionKindLabel(k proactive.ActionKind) string {
	switch k {
	case proactive.ActionMagicInk:
		return "Interactive Widget"
	case proactive.ActionOS:
		return osActionLabel()
	case proactive.ActionAgent:
		return "Smart Agent"
	case proactive.ActionLocal:
		return "Instant Transform"
	case proactive.ActionAI:
		return "Text (AI)"
	default:
		return "Text (AI)"
	}
}

func actionKindFromLabel(label string) proactive.ActionKind {
	switch label {
	case "Interactive Widget":
		return proactive.ActionMagicInk
	case "System Action", "macOS Action", "Windows Action":
		return proactive.ActionOS
	case "Smart Agent":
		return proactive.ActionAgent
	default:
		return proactive.ActionAI
	}
}

func outputModeLabel(m proactive.OutputMode) string {
	switch m {
	case proactive.OutputReplace:
		return "Replace text"
	case proactive.OutputCopy:
		return "Auto-copy"
	case proactive.OutputShow:
		return "Show result"
	default:
		return "Show result"
	}
}

func outputModeFromLabel(label string) proactive.OutputMode {
	switch label {
	case "Replace text":
		return proactive.OutputReplace
	case "Auto-copy":
		return proactive.OutputCopy
	default:
		return proactive.OutputShow
	}
}

func (p *Plugin) settingsActionsView(c *ui.Context) {
	pal := native.PaletteFor(c)

	ui.Column(c).FillWidth().Gap(settingsGap).Children(func() {
		ui.Row(c).FillWidth().Gap(12).Children(func() {
			p.actionDefaultPicker(c, pal, "set:def-ro", "Default (read-only)", p.setDefaultReadOnly)
			p.actionDefaultPicker(c, pal, "set:def-rw", "Default (editable)", p.setDefaultEditable)
		})

		ui.Box(c).FillWidth().Height(1).Background(pal.Hairline)

		ui.Column(c).FillWidth().Gap(10).Children(func() {
			ui.Row(c).FillWidth().AlignItems(ui.Center).Children(func() {
				ui.Column(c).Gap(2).Width(0).Grow(1).Children(func() {
					ui.Text(c, "Quick Menu").FontSize(13).FontWeight(600).TextColor(pal.Text)
					ui.Text(c, "Check actions to show in the ▾ dropdown and reorder them.").FontSize(12).TextColor(pal.Muted)
				})
				c.Key("act:new")
				btn := native.Button(c, "New", native.ButtonSecondary).Height(28)
				btn.OnClick(func() {
					p.resetLiveTest()
					p.editing = true
					p.editIsNew = true
					p.editErr = ""
					p.editDraft = proactive.Action{
						ID:         fmt.Sprintf("custom-%d", time.Now().UnixMilli()),
						Name:       "New Action",
						Category:   "Custom",
						Icon:       "sparkles",
						Kind:       proactive.ActionAI,
						OutputMode: proactive.OutputReplace,
						Pinned:     true,
					}
				})
			})

			ui.Column(c).FillWidth().Gap(4).Children(func() {
				for i, a := range p.actions {
					idx := i
					aCopy := a
					selected := p.editing && !p.editIsNew && p.editDraft.ID == a.ID
					c.Key("actrow:" + a.ID)
					rowBg := pal.DetailBg
					if selected {
						rowBg = pal.Selected
					}
					ui.Row(c).FillWidth().Height(36).Padding(0, 8).Radius(8).Gap(8).AlignItems(ui.Center).
						Background(rowBg).Border(1, pal.Hairline).Children(func() {
						pinned := aCopy.Pinned
						c.Key("actpin:" + a.ID)
						cb := native.Checkbox(c, &pinned, "").Tooltip("Show in quick dropdown")
						cb.OnChange(func() {
							aCopy.Pinned = pinned
							if err := p.db.SaveAction(aCopy); err != nil {
								p.host.Toast(ui.Toast{Title: "Couldn't update action", Description: err.Error(), Type: native.ToastError})
								return
							}
							p.reloadActions()
							if p.editing && p.editDraft.ID == aCopy.ID {
								p.editDraft.Pinned = pinned
							}
						})

						c.Key("actedit:" + a.ID)
						editBtn := ui.ButtonBase(c).Label(a.Name).Height(30).Width(0).Grow(1).Padding(0, 4).Cursor(ui.CursorPointer)
						editBtn.OnClick(func() {
							p.resetLiveTest()
							p.editing = true
							p.editIsNew = false
							p.editDraft = aCopy
							p.editErr = ""
						})
						editBtn.Children(func() {
							ui.Row(c).FillWidth().Gap(8).AlignItems(ui.Center).Children(func() {
								ui.Icon(c, actionIcon(a.Icon)).Width(14).Height(14).TextColor(pal.Orange)
								ui.Text(c, a.Name).FontSize(13).FontWeight(500).TextColor(pal.Text).Width(0).Grow(1).SingleLine()
								if a.Category != "" {
									ui.Text(c, a.Category).FontSize(11.5).TextColor(pal.Muted).SingleLine()
								}
							})
						})

						c.Key("actup:" + a.ID)
						up := iconButton(c, pal, "Move up", iconUp(), native.ButtonGhost, func() { p.moveAction(idx, -1) })
						up.Disabled(idx == 0)
						c.Key("actdn:" + a.ID)
						dn := iconButton(c, pal, "Move down", iconDown(), native.ButtonGhost, func() { p.moveAction(idx, 1) })
						dn.Disabled(idx == len(p.actions)-1)
					})
				}
			})

			p.renderActionEditorDialog(c, pal)
		})
	})
}

func (p *Plugin) renderActionEditorDialog(c *ui.Context, pal native.Palette) {
	d := &p.editDraft
	title := "Edit Action"
	if p.editIsNew {
		title = "New Action"
	}
	native.Dialog(c, &p.editing, 540, title, func() {
		ui.Scroll(c.Key("ed-scroll")).FillWidth().MaxHeight(560).Children(func() {
			ui.Column(c).FillWidth().Padding(18, 20).Gap(12).Children(func() {
				ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(8).Children(func() {
					ui.Text(c, title).FontSize(16).FontWeight(600).TextColor(pal.Text)
					ui.Spacer(c)
					if d.PresetID != "" && !p.editIsNew {
						c.Key("ed:reset")
						iconButton(c, pal, "Reset to default", iconUndo(), native.ButtonGhost, func() {
							for _, def := range DefaultActions() {
								if def.PresetID == d.PresetID {
									if err := p.db.ResetPreset(def); err != nil {
										p.editErr = err.Error()
										return
									}
									*d = def
									p.editErr = ""
									p.reloadActions()
									p.host.Toast(ui.Toast{Title: "Preset restored", Type: native.ToastInfo})
									break
								}
							}
						})
					}
					if d.PresetID == "" && !p.editIsNew {
						c.Key("ed:delete")
						iconButton(c, pal, "Delete", iconTrash(), native.ButtonGhost, func() {
							if err := p.db.DeleteAction(d.ID); err != nil {
								p.editErr = err.Error()
								return
							}
							p.closeActionEditor()
							p.reloadActions()
						})
					}
					c.Key("ed:close")
					iconButton(c, pal, "Close editor", iconClose(), native.ButtonGhost, p.closeActionEditor)
				})

				ui.Column(c).FillWidth().Gap(6).Children(func() {
					settingsLabel(c, pal, "Name")
					c.Key("ed:name")
					native.TextBox(c, &d.Name, native.TextBoxOptions{}).FillWidth().Height(controlHeight)
				})

				ui.Column(c).FillWidth().Gap(6).Children(func() {
					settingsLabel(c, pal, "Description")
					c.Key("ed:desc")
					native.TextBox(c, &d.Description, native.TextBoxOptions{}).FillWidth().Height(controlHeight)
				})

				ui.Row(c).FillWidth().Gap(12).Children(func() {
					ui.Column(c).Width(0).Grow(1).Gap(6).Children(func() {
						settingsLabel(c, pal, "Type")
						kindLabel := actionKindLabel(d.Kind)
						c.Key("ed:kind")
						sel := ui.Select(c, &kindLabel, []string{"Text (AI)", "Interactive Widget", osActionLabel(), "Smart Agent"}).FillWidth().Height(controlHeight)
						sel.OnChange(func() { d.Kind = actionKindFromLabel(kindLabel) })
					})
					ui.Column(c).Width(0).Grow(1).Gap(6).Children(func() {
						settingsLabel(c, pal, "Result")
						modeLabel := outputModeLabel(d.OutputMode)
						c.Key("ed:mode")
						sel := ui.Select(c, &modeLabel, []string{"Show result", "Replace text", "Auto-copy"}).FillWidth().Height(controlHeight)
						sel.OnChange(func() { d.OutputMode = outputModeFromLabel(modeLabel) })
					})
				})

				ui.Column(c).FillWidth().Gap(6).Children(func() {
					settingsLabel(c, pal, "Prompt").Tooltip("{{app}}, {{today}}, {{lang_a}}, {{lang_b}}")
					c.Key("ed:prompt")
					native.TextBox(c, &d.Prompt, native.TextBoxOptions{Multiline: true}).FillWidth().MinHeight(96).Placeholder("Use {{app}}, {{today}}, {{lang_a}}, {{lang_b}}")
				})

				c.Key("ed:pinned")
				native.Checkbox(c, &d.Pinned, "Show in quick dropdown")

				if p.editErr != "" {
					ui.Text(c, p.editErr).FontSize(12.5).TextColor(pal.Danger)
				}

				ui.Row(c).FillWidth().Gap(8).Children(func() {
					c.Key("ed:dup")
					iconButton(c, pal, "Duplicate", iconCopy(), native.ButtonSecondary, func() {
						cp := *d
						cp.ID = fmt.Sprintf("custom-%d", time.Now().UnixMilli())
						cp.PresetID = ""
						cp.Name += " Copy"
						*d = cp
						p.editIsNew = true
					})
					ui.Spacer(c)
					c.Key("ed:cancel")
					native.Button(c, "Cancel", native.ButtonSecondary).Height(controlHeight).OnClick(p.closeActionEditor)
					c.Key("ed:save")
					native.Button(c, "Save", native.ButtonPrimary).Height(controlHeight).OnClick(func() {
						if strings.TrimSpace(d.Name) == "" {
							p.editErr = "Name is required."
							return
						}
						savedName := d.Name
						if err := p.db.SaveAction(*d); err != nil {
							p.editErr = err.Error()
							return
						}
						p.editIsNew = false
						p.closeActionEditor()
						p.reloadActions()
						p.host.Toast(ui.Toast{Title: "Saved action", Description: savedName, Type: native.ToastSuccess})
					})
				})

				ui.Box(c).FillWidth().Height(1).Background(pal.Hairline)
				ui.Row(c).FillWidth().Gap(8).AlignItems(ui.Center).Children(func() {
					c.Key("ed:test-in")
					native.TextBox(c, &p.liveTestInput, native.TextBoxOptions{}).Width(0).Grow(1).Height(controlHeight).Placeholder("Test with sample text…")
					c.Key("ed:test")
					lbl := "Test"
					if p.liveTestRun {
						lbl = "Testing…"
					}
					btn := native.Button(c, lbl, native.ButtonSecondary).Height(controlHeight)
					btn.Disabled(p.liveTestRun)
					btn.OnClick(p.runActionLiveTest)
				})
				if p.liveTestErr != "" {
					ui.Text(c, p.liveTestErr).FontSize(12).TextColor(pal.Danger)
				} else if p.liveTestOut != "" {
					ui.Text(c, p.liveTestOut).FontSize(12.5).TextColor(pal.Text)
				}
			})
		})
	})
}

func (p *Plugin) runActionLiveTest() {
	sample := strings.TrimSpace(p.liveTestInput)
	if sample == "" {
		sample = "Please send me the Q4 numbers by tomorrow 3pm so we can review."
	}
	p.liveTestRun = true
	p.liveTestOut = ""
	p.liveTestErr = ""
	draft := p.editDraft
	langA, langB := "English", "Vietnamese"
	if p.setLangA != nil {
		langA = p.setLangA.Get()
	}
	if p.setLangB != nil {
		langB = p.setLangB.Get()
	}
	sysPrompt := BuildSystemPromptWithLangs(draft, "Koto", time.Now().Format("2006-01-02"), langA, langB)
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

func (p *Plugin) settingsTriggerView(c *ui.Context) {
	pal := native.PaletteFor(c)

	ui.Column(c).FillWidth().Gap(settingsGap).Children(func() {
		if p.bridge.SupportsNative() {
			if needsOSPermissions() {
				ui.Column(c).FillWidth().Gap(fieldGap).Children(func() {
					ui.Column(c).Gap(2).Children(func() {
						ui.Text(c, "macOS Permissions").FontSize(13).FontWeight(600).TextColor(pal.Text)
						ui.Text(c, "System Settings → Privacy & Security → Accessibility").FontSize(12).TextColor(pal.Muted)
					})
					settingsPermissionRow(c, pal, "perm:ax", "Accessibility", "Required to read selected text and replace in place",
						p.accessibilityTrusted(), "Open System Settings", func() {
							p.invalidatePermissions()
							p.bridge.RequestAccessibility()
						})
					settingsPermissionRow(c, pal, "perm:ocr", "Screen Recording", "Required for Screen OCR",
						p.screenCaptureTrusted(), "Open System Settings", func() {
							p.invalidatePermissions()
							p.bridge.RequestScreenCapture()
						})
				})
				ui.Box(c).FillWidth().Height(1).Background(pal.Hairline)
			}
		} else {
			ui.Box(c).FillWidth().Padding(10, 12).Radius(10).
				Background(pal.Warning.Alpha(0.12)).Border(1, pal.Warning.Alpha(0.35)).Children(func() {
				ui.Text(c, "Native selection and OS actions are unavailable in this build (run with native platform support).").
					FontSize(12).TextColor(pal.Text)
			})
			ui.Box(c).FillWidth().Height(1).Background(pal.Hairline)
		}

		trigOn := p.setTrigger != nil && p.setTrigger.Get()
		c.Key("set:trig")
		settingsSwitch(c, pal, &trigOn, "Show floating button on text selection", func() {
			p.setSelectionTrigger(trigOn)
		})

		ui.Column(c).FillWidth().Gap(4).Children(func() {
			aiOn := p.setAISuggest != nil && p.setAISuggest.Get()
			c.Key("set:aisug")
			settingsSwitch(c, pal, &aiOn, "AI Smart Suggestion on select", func() {
				if p.setAISuggest != nil {
					_ = p.setAISuggest.Set(aiOn)
				}
			})
			ui.Text(c, "Uses your AI model after a brief pause to pick the best action for the selected text.").FontSize(12).TextColor(pal.Muted)
		})

		ui.Row(c).FillWidth().Height(controlHeight).AlignItems(ui.Center).Gap(8).Children(func() {
			ui.Text(c, "Global shortcut").FontSize(13).TextColor(pal.Text).Width(140)
			ui.Box(c).Padding(3, 8).Radius(6).Background(pal.DetailBg).Border(1, pal.Hairline).Children(func() {
				ui.Text(c, triggerShortcutLabel()).FontSize(12).FontWeight(600).TextColor(pal.Text)
			})
			ui.Text(c, "Trigger on selection or open quick input").FontSize(12).TextColor(pal.Muted)
		})

		ui.Box(c).FillWidth().Height(1).Background(pal.Hairline)

		ignored := p.ignoredApps()
		ui.Column(c).FillWidth().Gap(fieldGap).Children(func() {
			ui.Text(c, "Paused Apps").FontSize(13).FontWeight(600).TextColor(pal.Text)
			if len(ignored) == 0 {
				ui.Text(c, "No paused apps. You can pause Koto on an app from the ▾ quick menu.").FontSize(12).TextColor(pal.Muted)
			} else {
				for _, app := range ignored {
					a := app
					c.Key("ign:" + a.BundleID)
					ui.Row(c).FillWidth().Height(32).Padding(0, 10).Radius(8).Gap(8).AlignItems(ui.Center).
						Background(pal.DetailBg).Border(1, pal.Hairline).Children(func() {
						ui.Text(c, a.AppName).FontSize(13).FontWeight(500).TextColor(pal.Text)
						if a.BundleID != a.AppName {
							ui.Text(c, a.BundleID).FontSize(11.5).TextColor(pal.Muted).Width(0).Grow(1).SingleLine()
						} else {
							ui.Spacer(c)
						}
						iconButton(c, pal, "Resume "+a.AppName, iconClose(), native.ButtonGhost, func() {
							p.unignoreApp(a.BundleID)
						})
					})
				}
			}
		})
	})
}

func (p *Plugin) settingsProviderView(c *ui.Context) {
	pal := native.PaletteFor(c)
	curPreset := p.setPreset.Get()
	baseURL := p.setBaseURL.Get()
	model := p.setModel.Get()

	ui.Column(c).FillWidth().Gap(settingsGap).Children(func() {
		ui.Column(c).FillWidth().Gap(fieldGap).Children(func() {
			settingsLabel(c, pal, "Provider")
			ui.Row(c).FillWidth().Wrap().Gap(fieldGap).Children(func() {
				for _, pr := range providerPresets {
					c.Key("pset:" + pr.ID)
					prCopy := pr
					native.Choice(c, pr.Label, curPreset == pr.ID, func() {
						_ = p.setPreset.Set(prCopy.ID)
						if prCopy.BaseURL != "" {
							_ = p.setBaseURL.Set(prCopy.BaseURL)
							p.customBaseDraft = prCopy.BaseURL
						}
						if prCopy.Model != "" {
							_ = p.setModel.Set(prCopy.Model)
							p.customModel = prCopy.Model
						}
						p.hasTestResult = false
					})
				}
			})
		})

		if curPreset == "custom" {
			ui.Column(c).FillWidth().Gap(fieldGap).Children(func() {
				settingsLabel(c, pal, "Base URL")
				c.Key("set:baseurl")
				box := native.TextBox(c, &p.customBaseDraft, native.TextBoxOptions{}).FillWidth().Height(controlHeight).
					Placeholder(llm.DefaultBaseURL)
				box.OnChange(func() {
					_ = p.setBaseURL.Set(strings.TrimSpace(p.customBaseDraft))
					if p.customBaseDraft != baseURL {
						p.hasTestResult = false
					}
				})
			})

			ui.Column(c).FillWidth().Gap(fieldGap).Children(func() {
				settingsLabel(c, pal, "Model")
				c.Key("set:model")
				box := native.TextBox(c, &p.customModel, native.TextBoxOptions{}).FillWidth().Height(controlHeight).
					Placeholder(llm.DefaultModel)
				box.OnChange(func() {
					_ = p.setModel.Set(strings.TrimSpace(p.customModel))
					if p.customModel != model {
						p.hasTestResult = false
					}
				})
			})
		} else {
			ui.Text(c, "Model: "+model).FontSize(12).TextColor(pal.Muted)
		}

		ui.Column(c).FillWidth().Gap(fieldGap).Children(func() {
			ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(fieldGap).Children(func() {
				settingsLabel(c, pal, "API Key").Tooltip("Stored in " + secretStoreName())
				if p.apiKey == "" && p.envKeyPresent {
					ui.Box(c).Padding(2, 6).Radius(6).Background(pal.GreenBadge.Alpha(0.12)).Children(func() {
						ui.Text(c, "env").FontSize(12).FontWeight(500).TextColor(pal.GreenBadge).Tooltip("Using OPENCODE_API_KEY")
					})
				}
			})
			c.Key("set:apikey")
			ui.Row(c).FillWidth().Gap(fieldGap).AlignItems(ui.Center).Children(func() {
				keyBox := native.TextBox(c, &p.apiKeyDraft, native.TextBoxOptions{}).Width(0).Grow(1).Height(controlHeight).
					Password().Placeholder("sk-…")
				keyBox.OnSubmit(p.saveDraftAPIKey)
				c.Key("set:savekey")
				native.Button(c, "Save", native.ButtonSecondary).Height(controlHeight).OnClick(p.saveDraftAPIKey)
			})
		})

		ui.Row(c).FillWidth().Gap(fieldGap).AlignItems(ui.Center).Children(func() {
			c.Key("set:testconn")
			lbl := "Test"
			if p.testingConn {
				lbl = "Testing…"
			}
			btn := native.Button(c, lbl, native.ButtonSecondary).Height(controlHeight)
			btn.Disabled(p.testingConn)
			btn.OnClick(p.testProviderConnection)

			if p.hasTestResult {
				col := pal.GreenBadge
				if !p.testOK {
					col = pal.Danger
				}
				ui.Text(c, p.testMsg).FontSize(13).TextColor(col)
			}
		})
	})
}

func (p *Plugin) settingsGeneralView(c *ui.Context) {
	pal := native.PaletteFor(c)

	ui.Column(c).FillWidth().Gap(settingsGap).Children(func() {
		// 1. Languages
		ui.Column(c).FillWidth().Gap(fieldGap).Children(func() {
			settingsLabel(c, pal, "Translation Languages")
			ui.Row(c).FillWidth().Gap(8).AlignItems(ui.Center).Children(func() {
				c.Key("set:lang-a")
				boxA := native.TextBox(c, &p.langADraft, native.TextBoxOptions{}).Width(0).Grow(1).Height(controlHeight).Placeholder("English")
				boxA.OnChange(func() {
					if p.setLangA != nil {
						_ = p.setLangA.Set(strings.TrimSpace(p.langADraft))
					}
				})
				c.Key("set:lang-swap")
				iconButton(c, pal, "Swap languages", iconSwap(), native.ButtonGhost, func() {
					p.langADraft, p.langBDraft = p.langBDraft, p.langADraft
					if p.setLangA != nil {
						_ = p.setLangA.Set(strings.TrimSpace(p.langADraft))
					}
					if p.setLangB != nil {
						_ = p.setLangB.Set(strings.TrimSpace(p.langBDraft))
					}
				})
				c.Key("set:lang-b")
				boxB := native.TextBox(c, &p.langBDraft, native.TextBoxOptions{}).Width(0).Grow(1).Height(controlHeight).Placeholder("Vietnamese")
				boxB.OnChange(func() {
					if p.setLangB != nil {
						_ = p.setLangB.Set(strings.TrimSpace(p.langBDraft))
					}
				})
			})
		})

		ui.Box(c).FillWidth().Height(1).Background(pal.Hairline)

		// 2. Selection Pill, Permissions & Paused Apps
		trigOn := p.setTrigger != nil && p.setTrigger.Get()
		c.Key("set:trig")
		settingsSwitch(c, pal, &trigOn, "Show pill on text selection ("+triggerShortcutLabel()+")", func() {
			p.setSelectionTrigger(trigOn)
		})

		if needsOSPermissions() && p.bridge.SupportsNative() {
			ui.Column(c).FillWidth().Gap(fieldGap).Children(func() {
				settingsPermissionRow(c, pal, "perm:ax", "Accessibility", "Required to read selected text and replace in place",
					p.accessibilityTrusted(), "Open System Settings", func() {
						p.invalidatePermissions()
						p.bridge.RequestAccessibility()
					})
				settingsPermissionRow(c, pal, "perm:ocr", "Screen Recording", "Required for Screen OCR",
					p.screenCaptureTrusted(), "Open System Settings", func() {
						p.invalidatePermissions()
						p.bridge.RequestScreenCapture()
					})
			})
		}

		if ignored := p.ignoredApps(); len(ignored) > 0 {
			ui.Column(c).FillWidth().Gap(fieldGap).Children(func() {
				settingsLabel(c, pal, "Paused Apps")
				for _, app := range ignored {
					a := app
					c.Key("ign:" + a.BundleID)
					ui.Row(c).FillWidth().Height(32).Padding(0, 10).Radius(8).Gap(8).AlignItems(ui.Center).
						Background(pal.DetailBg).Border(1, pal.Hairline).Children(func() {
						ui.Text(c, a.AppName).FontSize(13).FontWeight(500).TextColor(pal.Text)
						if a.BundleID != a.AppName {
							ui.Text(c, a.BundleID).FontSize(11.5).TextColor(pal.Muted).Width(0).Grow(1).SingleLine()
						} else {
							ui.Spacer(c)
						}
						iconButton(c, pal, "Resume "+a.AppName, iconClose(), native.ButtonGhost, func() {
							p.unignoreApp(a.BundleID)
						})
					})
				}
			})
		}

		ui.Box(c).FillWidth().Height(1).Background(pal.Hairline)

		// 3. Startup
		if !p.headless && mygo.App.IsReady() {
			if !p.loginChecked {
				p.openAtLogin = mygo.App.OpenAtLogin()
				p.loginChecked = true
			}
			atLogin := p.openAtLogin
			c.Key("set:login")
			settingsSwitch(c, pal, &atLogin, "Start Koto at login", func() {
				if err := mygo.App.SetOpenAtLogin(atLogin); err != nil {
					p.host.Toast(ui.Toast{Title: "Login item failed", Description: err.Error(), Type: native.ToastError})
					p.openAtLogin = mygo.App.OpenAtLogin()
					return
				}
				p.openAtLogin = atLogin
			})
		} else {
			ui.Text(c, "Startup preferences are available in the desktop app.").FontSize(12.5).TextColor(pal.Muted)
		}
	})
}
