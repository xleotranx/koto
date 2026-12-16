package proactive

import (
	kitsettings "github.com/xleotranx/wada-kit/contract/settings"

	"github.com/egoist/mygo"
)

func (p *Plugin) initTray() {
	items := []*mygo.MenuItem{
		{
			Label: "Open Koto Actions",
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
	if p.openDesk != nil {
		items = append(items, &mygo.MenuItem{
			Label: "Show or Hide Desktop Widgets",
			Click: func(*mygo.MenuItem, *mygo.Window) { p.ctx.Post(p.toggleDesktop) },
		})
	}
	items = append(items,
		&mygo.MenuItem{Type: mygo.MenuItemSeparator},
		&mygo.MenuItem{
			Label: "Settings…",
			Click: func(*mygo.MenuItem, *mygo.Window) {
				p.ctx.Post(func() {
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
		p.tray = tray
	}
}
