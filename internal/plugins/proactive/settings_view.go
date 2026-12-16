package proactive

import (
	"fmt"
	"strings"

	"koto/internal/llm"

	"github.com/xleotranx/wada-kit/native"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
)

func (p *Plugin) settingsProviderView(c *ui.Context) {
	pal := native.PaletteFor(c)
	curPreset := p.setPreset.Get()
	baseURL := p.setBaseURL.Get()
	model := p.setModel.Get()

	ui.Column(c).FillWidth().Gap(16).Children(func() {
		ui.Column(c).FillWidth().Gap(8).Children(func() {
			ui.Text(c, "Provider preset").FontSize(13).FontWeight(500).TextColor(pal.Text)
			ui.Row(c).FillWidth().Wrap().Gap(8).Children(func() {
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

		ui.Column(c).FillWidth().Gap(6).Children(func() {
			ui.Text(c, "Base URL").FontSize(13).FontWeight(500).TextColor(pal.Text)
			c.Key("set:baseurl")
			box := native.TextBox(c, &p.customBaseDraft, native.TextBoxOptions{}).FillWidth().
				Placeholder(llm.DefaultBaseURL)
			box.OnChange(func() {
				_ = p.setBaseURL.Set(strings.TrimSpace(p.customBaseDraft))
				if p.customBaseDraft != baseURL {
					p.hasTestResult = false
				}
			})
		})

		ui.Column(c).FillWidth().Gap(6).Children(func() {
			ui.Text(c, "Default model ID").FontSize(13).FontWeight(500).TextColor(pal.Text)
			c.Key("set:model")
			box := native.TextBox(c, &p.customModel, native.TextBoxOptions{}).FillWidth().
				Placeholder(llm.DefaultModel)
			box.OnChange(func() {
				_ = p.setModel.Set(strings.TrimSpace(p.customModel))
				if p.customModel != model {
					p.hasTestResult = false
				}
			})
			ui.Text(c, "Defaults to OpenCode Go with "+llm.DefaultModel+".").FontSize(11.5).TextColor(pal.Muted)
		})

		ui.Column(c).FillWidth().Gap(6).Children(func() {
			ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(8).Children(func() {
				ui.Text(c, "API Key (stored in macOS Keychain)").FontSize(13).FontWeight(500).TextColor(pal.Text)
				if p.apiKey == "" && p.envKeyPresent {
					ui.Text(c, "· Using OPENCODE_API_KEY env").FontSize(11.5).TextColor(pal.GreenBadge)
				}
			})
			c.Key("set:apikey")
			ui.Row(c).FillWidth().Gap(8).AlignItems(ui.Center).Children(func() {
				keyBox := native.TextBox(c, &p.apiKeyDraft, native.TextBoxOptions{}).Width(0).Grow(1).
					Password().Placeholder("sk-… (leave empty to use OPENCODE_API_KEY)")
				keyBox.OnSubmit(p.saveDraftAPIKey)
				c.Key("set:savekey")
				native.Button(c, "Save Key", native.ButtonSecondary).Height(30).OnClick(p.saveDraftAPIKey)
			})
		})

		ui.Row(c).FillWidth().Gap(10).AlignItems(ui.Center).Children(func() {
			c.Key("set:testconn")
			lbl := "Test Connection"
			if p.testingConn {
				lbl = "Testing…"
			}
			btn := native.Button(c, lbl, native.ButtonSecondary)
			btn.Disabled(p.testingConn)
			btn.OnClick(p.testProviderConnection)

			if p.hasTestResult {
				col := pal.GreenBadge
				if !p.testOK {
					col = pal.Danger
				}
				ui.Text(c, p.testMsg).FontSize(12.5).TextColor(col)
			}
		})
	})
}

func (p *Plugin) settingsCaptureView(c *ui.Context) {
	pal := native.PaletteFor(c)
	trig := p.setTrigger.Get()
	curHK := p.setHotkey.Get()
	curQuick := p.setQuickAct.Get()

	ui.Column(c).FillWidth().Gap(16).Children(func() {
		ui.Column(c).FillWidth().Gap(8).Children(func() {
			ui.Text(c, "Global Spotlight shortcut").FontSize(13).FontWeight(500).TextColor(pal.Text)
			ui.Row(c).FillWidth().Wrap().Gap(8).Children(func() {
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
		native.Switch(c, &trig, "Show floating quick trigger when selecting text").OnChange(func() {
			_ = p.setTrigger.Set(trig)
			p.bridge.SetMouseMonitorEnabled(trig)
		})

		ui.Column(c).FillWidth().Gap(6).Children(func() {
			ui.Text(c, "Quick trigger default action").FontSize(13).FontWeight(500).TextColor(pal.Text)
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
				ui.Select(c, &selName, names).Width(260).OnChange(func() {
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
			native.Switch(c, &atLogin, "Start Koto at login").OnChange(func() {
				if err := mygo.App.SetOpenAtLogin(atLogin); err != nil {
					p.host.Toast(ui.Toast{Title: "Login item failed", Description: err.Error(), Type: native.ToastError})
				}
			})
		}

		// macOS Permissions
		if p.bridge.SupportsNative() {
			ui.Box(c).FillWidth().Height(1).Background(pal.Hairline)
			ui.Column(c).FillWidth().Gap(10).Children(func() {
				ui.Text(c, "macOS Permissions").FontSize(13).FontWeight(600).TextColor(pal.Text)

				axTrusted := p.bridge.AccessibilityTrusted()
				ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(10).Children(func() {
					status := "Missing (needed for selection capture & Ghost Replace)"
					col := pal.Warning
					if axTrusted {
						status = "Granted"
						col = pal.GreenBadge
					}
					ui.Text(c, fmt.Sprintf("Accessibility: %s", status)).FontSize(12.5).TextColor(col)
					ui.Spacer(c)
					if !axTrusted {
						c.Key("perm:ax")
						native.Button(c, "Grant Accessibility…", native.ButtonSecondary).Height(26).
							OnClick(p.bridge.RequestAccessibility)
					}
				})

				scrTrusted := p.bridge.ScreenCaptureTrusted()
				ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(10).Children(func() {
					status := "Missing (needed for Screen OCR)"
					col := pal.Warning
					if scrTrusted {
						status = "Granted"
						col = pal.GreenBadge
					}
					ui.Text(c, fmt.Sprintf("Screen Recording: %s", status)).FontSize(12.5).TextColor(col)
					ui.Spacer(c)
					if !scrTrusted {
						c.Key("perm:scr")
						native.Button(c, "Grant Screen Recording…", native.ButtonSecondary).Height(26).
							OnClick(p.bridge.RequestScreenCapture)
					}
				})
			})
		}
	})
}
