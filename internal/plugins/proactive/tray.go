package proactive

import (
	"runtime"

	kitsettings "github.com/xleotranx/wada-kit/contract/settings"

	"github.com/egoist/mygo"
)

func (p *Plugin) initTray() {
	trigOn := p.setTrigger != nil && p.setTrigger.Get()
	items := []*mygo.MenuItem{
		{
			Label: "Open Koto",
			Click: func(*mygo.MenuItem, *mygo.Window) {
				p.ctx.Post(func() {
					p.showTab(tabRun)
				})
			},
		},
	}
	if p.bridge.SupportsNative() {
		items = append(items, &mygo.MenuItem{
			Label: "Scan Screen (OCR)…",
			Click: func(*mygo.MenuItem, *mygo.Window) {
				p.ctx.Post(p.startScreenOCR)
			},
		})
	}
	p.trayTriggerItem = &mygo.MenuItem{
		Label:   "Selection Trigger",
		Type:    mygo.MenuItemCheckbox,
		Checked: trigOn,
		Click: func(it *mygo.MenuItem, _ *mygo.Window) {
			checked := it.IsChecked()
			p.ctx.Post(func() {
				p.setSelectionTrigger(checked)
			})
		},
	}
	items = append(items, p.trayTriggerItem)
	if p.openDesk != nil {
		items = append(items, &mygo.MenuItem{
			Label: "Show or Hide Desktop Widgets",
			Click: func(*mygo.MenuItem, *mygo.Window) { p.ctx.Post(p.toggleDesktop) },
		})
	}
	items = append(items,
		&mygo.MenuItem{Type: mygo.MenuItemSeparator},
		&mygo.MenuItem{
			Label: "History",
			Click: func(*mygo.MenuItem, *mygo.Window) {
				p.ctx.Post(func() {
					p.showTab(tabHistory)
				})
			},
		},
		&mygo.MenuItem{
			Label: "Settings…",
			Click: func(*mygo.MenuItem, *mygo.Window) {
				p.ctx.Post(func() {
					p.endSelection()
					p.host.SetHidden(false)
					p.host.ShowPage(kitsettings.PageID)
				})
			},
		},
		&mygo.MenuItem{Type: mygo.MenuItemSeparator},
		&mygo.MenuItem{
			Label: "Quit Koto",
			Click: func(*mygo.MenuItem, *mygo.Window) { mygo.App.Quit() },
		},
	)
	tray, err := mygo.NewTray(mygo.TrayOptions{
		ID:             "koto-tray",
		Icon:           trayIcon,
		IconIsTemplate: true,
		ToolTip:        "Koto — Proactive Actions",
		Menu:           mygo.NewMenu(items),
	})
	if err == nil {
		if runtime.GOOS == "windows" {
			tray.OnClick(func() {
				p.ctx.Post(func() {
					p.showTab(tabRun)
				})
			})
		}
		p.tray = tray
	}
}
