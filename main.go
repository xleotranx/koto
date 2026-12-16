package main

import (
	"koto/internal/plugins/proactive"

	"github.com/xleotranx/wada-kit/plugins/inspector"
	"github.com/xleotranx/wada-kit/plugins/settings"
	"github.com/xleotranx/wada-kit/shell"
)

var kotoApp = shell.App{
	Name:      "Koto",
	Folder:    "koto",
	Env:       "KOTO",
	Width:     1040,
	Height:    720,
	MinWidth:  760,
	MinHeight: 520,
	Menus:     []string{"File", "Actions", "View", "Help"},
}

func main() {
	shell.Run(kotoApp,
		proactive.New(),
		inspector.New,
		settings.New,
	)
}
