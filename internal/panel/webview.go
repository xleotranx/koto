// Adapted from wada-kit v0.6.0 shell (see LICENSE).
package panel

import (
	"context"
	"sync"

	"github.com/xleotranx/wada-kit/contract/shell"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
)

// webPage is a mygo.WebView of the shell's window, as plugins see it.
type webPage struct {
	v *mygo.WebView
	t *pageTitle
}

var _ shell.WebView = webPage{}

func newWebPage(win *mygo.Window) (shell.WebView, error) {
	v, err := win.NewWebView(mygo.WebViewOptions{})
	if err != nil {
		return nil, err
	}
	p := webPage{v: v, t: &pageTitle{}}
	// The title is tracked before any plugin listens, so a plugin's OnChange
	// reads the new one. Preventing the event keeps the window's own title.
	v.Page().OnDidNavigate(func(string) { p.t.navigated() })
	v.Page().OnPageTitleUpdated(func(e *mygo.TitleEvent) { e.PreventDefault(); p.t.titled(e.Title) })
	return p, nil
}

func (p webPage) Show(c *ui.Context) ui.Element { return ui.WebView(c, p.v) }
func (p webPage) LoadFile(path string) error    { return p.v.Page().LoadFile(path) }
func (p webPage) LoadURL(url string) error      { return p.v.Page().LoadURL(url) }
func (p webPage) Reload()                       { p.v.Page().ReloadIgnoringCache() }
func (p webPage) GoBack()                       { p.v.Page().GoBack() }
func (p webPage) GoForward()                    { p.v.Page().GoForward() }
func (p webPage) CanGoBack() bool               { return p.v.Page().CanGoBack() }
func (p webPage) CanGoForward() bool            { return p.v.Page().CanGoForward() }
func (p webPage) URL() string                   { return p.v.Page().URL() }
func (p webPage) Title() string                 { return p.t.get() }
func (p webPage) SetZoom(f float64)             { p.v.Page().SetZoomFactor(f) }
func (p webPage) Capture() ([]byte, error)      { return p.v.CapturePage() }
func (p webPage) Close()                        { p.v.Destroy() }

func (p webPage) Eval(ctx context.Context, code string) (any, error) {
	return p.v.Page().EvalContext(ctx, code)
}

func (p webPage) OnChange(fn func()) (off func()) {
	offNav := p.v.Page().OnDidNavigate(func(string) { fn() })
	offTitle := p.v.Page().OnPageTitleUpdated(func(*mygo.TitleEvent) { fn() })
	return func() { offNav(); offTitle() }
}

// pageTitle is the title of the page a web view shows. MyGo reports it as
// it changes and keeps none, and Title is read from any goroutine.
type pageTitle struct {
	mu    sync.Mutex
	title string
}

// navigated forgets the title of the page the view left: the next page may
// never name itself.
func (t *pageTitle) navigated() { t.titled("") }

func (t *pageTitle) titled(title string) {
	t.mu.Lock()
	t.title = title
	t.mu.Unlock()
}

func (t *pageTitle) get() string {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.title
}
