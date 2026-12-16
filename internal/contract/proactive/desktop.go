package proactive

import (
	"github.com/egoist/mygo/ui"
	"github.com/xleotranx/wada-kit/contract/shell"
)

// DesktopBounds is the place of a desktop widget, in display points from the
// top left.
type DesktopBounds struct{ X, Y, W, H int }

// DesktopWindow is the window of one widget on the desktop. Use it on the UI
// thread.
type DesktopWindow interface {
	// Web is the page of the window, for its view to show.
	Web() shell.WebView
	Bounds() DesktopBounds
	SetBounds(b DesktopBounds)
	// OnMove calls fn, on the UI thread, as the window moves or changes size.
	OnMove(fn func())
	// Show shows the window without giving it the keyboard.
	Show()
	Hide()
	// Handle is the native window, for platform.Bridge.SetDesktopLevel.
	Handle() uintptr
	Invalidate()
	Close()
}

// OpenDesktopWindow makes a hidden window at b that view draws.
type OpenDesktopWindow func(title string, b DesktopBounds, view func(c *ui.Context)) (DesktopWindow, error)
