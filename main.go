package main

import (
	"koto/internal/panel"
	"koto/internal/plugins/proactive"

	"github.com/egoist/mygo"
	"github.com/xleotranx/wada-kit/kernel"
	"github.com/xleotranx/wada-kit/plugins/inspector"
	"github.com/xleotranx/wada-kit/plugins/settings"
)

func main() {
	panel.Run(func(win *mygo.Window, fit func(int, int)) []kernel.Factory {
		return []kernel.Factory{proactive.New(proactive.WithPanel(win, fit), proactive.WithDesktop(panel.OpenDesktopWindow)), inspector.New, settings.New}
	})
}
