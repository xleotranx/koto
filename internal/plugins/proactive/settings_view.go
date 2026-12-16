package proactive

import (
	"strings"

	"koto/internal/llm"

	"github.com/xleotranx/wada-kit/native"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
)

const (
	settingsGap   = 24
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

func settingsPermissionRow(c *ui.Context, pal native.Palette, name, tip string, granted bool, grantLabel string, on func()) {
	ui.Row(c).FillWidth().Height(controlHeight).AlignItems(ui.Center).Gap(fieldGap).Children(func() {
		status, col := "Missing", pal.Warning
		if granted {
			status, col = "Granted", pal.GreenBadge
		}
		ui.Text(c, name).FontSize(13).TextColor(pal.Text).Tooltip(tip).Width(140).SingleLine()
		ui.Text(c, status).FontSize(12).FontWeight(500).TextColor(col)
		ui.Spacer(c)
		if !granted {
			b := native.Button(c, "", native.ButtonSecondary).Label(grantLabel).Tooltip(grantLabel+"…").Width(controlHeight).Height(controlHeight).Padding(0).Center().Shrink(0)
			b.Children(func() { ui.Icon(c, iconCheck()).Width(15).Height(15).TextColor(pal.Text) })
			b.OnClick(on)
		}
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

		ui.Column(c).FillWidth().Gap(fieldGap).Children(func() {
			ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(fieldGap).Children(func() {
				settingsLabel(c, pal, "API Key").Tooltip("Stored in macOS Keychain")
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

func (p *Plugin) settingsCaptureView(c *ui.Context) {
	pal := native.PaletteFor(c)
	trig := p.setTrigger.Get()
	curHK := p.setHotkey.Get()
	curQuick := p.setQuickAct.Get()

	ui.Column(c).FillWidth().Gap(settingsGap).Children(func() {
		ui.Column(c).FillWidth().Gap(fieldGap).Children(func() {
			settingsLabel(c, pal, "Spotlight shortcut")
			ui.Row(c).FillWidth().Wrap().Gap(fieldGap).Children(func() {
				for _, opt := range hotkeyOptions {
					c.Key("hk:" + opt.ID)
					o := opt
					native.Choice(c, o.Label, curHK == o.ID, func() {
						if err := p.setHotkey.Set(o.ID); err != nil {
							p.host.Toast(ui.Toast{Title: "Couldn't change the shortcut", Description: err.Error(), Type: native.ToastError})
							return
						}
						p.registerHotkey()
						p.host.Toast(ui.Toast{Title: "Shortcut updated", Description: o.Label, Type: native.ToastInfo})
					})
				}
			})
		})

		c.Key("set:trigger")
		settingsSwitch(c, pal, &trig, "Floating trigger on selection", func() {
			_ = p.setTrigger.Set(trig)
			p.bridge.SetMouseMonitorEnabled(trig)
		})

		ui.Column(c).FillWidth().Gap(fieldGap).Children(func() {
			settingsLabel(c, pal, "Quick trigger action")
			names := make([]string, 0, len(p.actions))
			selName := "Interactive Checklist"
			for _, a := range p.actions {
				names = append(names, a.Name)
				if a.ID == curQuick {
					selName = a.Name
				}
			}
			if len(names) > 0 {
				c.Key("set:quickact")
				ui.Select(c, &selName, names).Width(280).Height(controlHeight).OnChange(func() {
					for _, a := range p.actions {
						if a.Name == selName {
							_ = p.setQuickAct.Set(a.ID)
							break
						}
					}
				})
			}
		})

		if !p.headless && mygo.App.IsReady() {
			atLogin := mygo.App.OpenAtLogin()
			c.Key("set:login")
			settingsSwitch(c, pal, &atLogin, "Start Koto at login", func() {
				if err := mygo.App.SetOpenAtLogin(atLogin); err != nil {
					p.host.Toast(ui.Toast{Title: "Login item failed", Description: err.Error(), Type: native.ToastError})
				}
			})
		}

		// macOS Permissions
		if p.bridge.SupportsNative() {
			ui.Column(c).FillWidth().Gap(16).Children(func() {
				ui.Box(c).FillWidth().Height(1).Background(pal.Hairline)
				ui.Column(c).FillWidth().Gap(fieldGap).Children(func() {
					ui.Text(c, "macOS Permissions").FontSize(13).FontWeight(600).TextColor(pal.Text)
					settingsPermissionRow(c, pal, "Accessibility", "Needed for selection capture & Ghost Replace",
						p.bridge.AccessibilityTrusted(), "Grant Accessibility", p.bridge.RequestAccessibility)
					settingsPermissionRow(c, pal, "Screen Recording", "Needed for Screen OCR",
						p.bridge.ScreenCaptureTrusted(), "Grant Screen Recording", p.bridge.RequestScreenCapture)
				})
			})
		}
	})
}
