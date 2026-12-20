package panel

import (
	"koto/internal/contract/proactive"

	"github.com/xleotranx/wada-kit/contract/shell"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
)

type desktopWindow struct {
	win *mygo.Window
	web shell.WebView
}

// OpenDesktopWindow is a proactive.OpenDesktopWindow that makes panels, so that
// a click in a widget leaves the app in front active. The WebView is created
// lazily only when Web() is called, keeping native OpenUI widgets lightweight.
func OpenDesktopWindow(title string, b proactive.DesktopBounds, view func(*ui.Context)) (proactive.DesktopWindow, error) {
	win := mygo.NewWindow(mygo.WindowOptions{
		Title: title, Width: b.W, Height: b.H, MinWidth: 220, MinHeight: 100,
		Panel: true, Frameless: true, Transparent: true, CornerRadius: 16, Hidden: true,
		DisableMinimize: true, DisableMaximize: true, DisableFullScreen: true,
		Content: ui.View(view),
	})
	d := &desktopWindow{win: win}
	d.SetBounds(b)
	return d, nil
}

func (d *desktopWindow) Web() shell.WebView {
	if d.web == nil {
		if web, err := newWebPage(d.win); err == nil {
			d.web = web
		}
	}
	return d.web
}
func (d *desktopWindow) Show()           { d.win.ShowInactive() }
func (d *desktopWindow) Hide()           { d.win.Hide() }
func (d *desktopWindow) Handle() uintptr { return d.win.NativeHandle() }
func (d *desktopWindow) Invalidate()     { d.win.Invalidate() }

func (d *desktopWindow) Bounds() proactive.DesktopBounds {
	b := d.win.Bounds()
	return proactive.DesktopBounds{X: b.X, Y: b.Y, W: b.Width, H: b.Height}
}

func (d *desktopWindow) SetBounds(b proactive.DesktopBounds) {
	d.win.SetBounds(mygo.Rectangle{X: b.X, Y: b.Y, Width: b.W, Height: b.H})
}

func (d *desktopWindow) OnMove(fn func()) {
	d.win.OnMove(fn)
	d.win.OnResize(fn)
}

func (d *desktopWindow) Close() {
	if d.web != nil {
		d.web.Close()
		d.web = nil
	}
	d.win.Destroy()
}
