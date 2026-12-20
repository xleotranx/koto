package proactive

import (
	"context"
	"os"
	"slices"
	"strings"
	"testing"

	"koto/internal/contract/proactive"
	"koto/internal/store"

	"github.com/egoist/mygo/ui"
	"github.com/xleotranx/wada-kit/contract/shell"
	"github.com/xleotranx/wada-kit/kittest"
)

type fakeDeskWindow struct {
	web     *kittest.WebView
	bounds  proactive.DesktopBounds
	view    func(*ui.Context)
	moved   func()
	visible bool
	closed  bool
}

func (f *fakeDeskWindow) Web() shell.WebView {
	if f.web == nil {
		return nil
	}
	return f.web
}
func (f *fakeDeskWindow) Bounds() proactive.DesktopBounds     { return f.bounds }
func (f *fakeDeskWindow) SetBounds(b proactive.DesktopBounds) { f.bounds = b }
func (f *fakeDeskWindow) OnMove(fn func())                    { f.moved = fn }
func (f *fakeDeskWindow) Show()                               { f.visible = true }
func (f *fakeDeskWindow) Hide()                               { f.visible = false }
func (f *fakeDeskWindow) Handle() uintptr                     { return 0 }
func (f *fakeDeskWindow) Invalidate()                         {}
func (f *fakeDeskWindow) Close()                              { f.closed = true }

// report makes the page tell of a change, as reportScript does.
func (f *fakeDeskWindow) report(state string, height float64) {
	f.web.EvalFunc = reporting(state, height)
	f.web.Navigate(f.web.URL(), "report")
}

func reporting(state string, height float64) func(context.Context, string) (any, error) {
	return func(context.Context, string) (any, error) {
		return map[string]any{"state": state, "height": height}, nil
	}
}

// newDeskRig is a widget rig with a desktop and a widget pinned to it.
func newDeskRig(t *testing.T) (*rig, *[]*fakeDeskWindow) {
	t.Helper()
	r := newWidgetRig(t)
	wins := &[]*fakeDeskWindow{}
	r.openDesk = func(_ string, b proactive.DesktopBounds, view func(*ui.Context)) (proactive.DesktopWindow, error) {
		w := &fakeDeskWindow{web: &kittest.WebView{}, bounds: b, view: view}
		*wins = append(*wins, w)
		return w, nil
	}
	r.host.Web = func(int) *kittest.WebView { return &kittest.WebView{EvalFunc: reporting(`{"n":"1"}`, 0)} }
	r.inputText = "move the design review"
	r.runWorkbenchAction(r.action(t, "magic-diagram"))
	r.h.Flush()
	r.clickPanel(t, "Pin to Desktop")
	if len(*wins) != 1 || !(*wins)[0].visible {
		t.Fatalf("windows = %+v, toasts = %q", *wins, r.host.Toasts)
	}
	return r, wins
}

func (r *rig) clickPanel(t *testing.T, label string) {
	t.Helper()
	tt := ui.NewTester(func(c *ui.Context) { r.workbenchView(c) }, 800, 660)
	tt.Frame()
	if err := tt.Click(label); err != nil {
		t.Fatal(err)
	}
	r.h.Flush()
}

func page(t *testing.T, w *fakeDeskWindow) string {
	t.Helper()
	b, err := os.ReadFile(w.web.Loaded[len(w.web.Loaded)-1])
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func TestPinnedWidgetKeepsItsStateAndPlace(t *testing.T) {
	r, wins := newDeskRig(t)
	w := (*wins)[0]
	if doc := page(t, w); !strings.Contains(doc, "Vote") || !strings.Contains(doc, `{&#34;n&#34;:&#34;1&#34;}`) {
		t.Fatalf("the desktop page lost the widget or what the user did in the panel:\n%s", doc)
	}
	w.report(`{"n":"2"}`, 300)
	r.h.Flush()
	if w.bounds.H != 300+deskBar {
		t.Errorf("height = %d", w.bounds.H)
	}
	w.bounds = proactive.DesktopBounds{X: 50, Y: 60, W: 400, H: 420}
	w.moved()
	w.report(`{"n":"3"}`, 900) // the user's size stands
	r.h.Flush()
	saved, err := r.db.ListWidgets()
	if err != nil || len(saved) != 1 || saved[0].State != `{"n":"3"}` || saved[0].Bounds != w.bounds ||
		saved[0].Source != testWidget || saved[0].Input != "move the design review" {
		t.Fatalf("saved = %+v, %v", saved, err)
	}

	r.closeDesktop()
	if !w.closed {
		t.Error("window left open")
	}
	r.restoreDesktop()
	again := (*wins)[1]
	if !again.visible || again.bounds != w.bounds || !strings.Contains(page(t, again), `{&#34;n&#34;:&#34;3&#34;}`) {
		t.Fatalf("restored %+v", again)
	}
}

func TestOpenDeskWidgetRejectsMissingWebView(t *testing.T) {
	r := newRig(t)
	var win *fakeDeskWindow
	r.openDesk = func(_ string, b proactive.DesktopBounds, _ func(*ui.Context)) (proactive.DesktopWindow, error) {
		win = &fakeDeskWindow{bounds: b}
		return win, nil
	}
	err := r.openDeskWidget(store.Widget{
		ID: "w-html", Title: "HTML", Format: "html", Source: "<b>hi</b>",
		Bounds: proactive.DesktopBounds{W: 340, H: 240},
	}, false)
	if err == nil || len(r.desk) != 0 || win == nil || !win.closed {
		t.Fatalf("err=%v desk=%d win=%+v", err, len(r.desk), win)
	}
}

func TestDesktopWidgetControls(t *testing.T) {
	r, wins := newDeskRig(t)
	w, d := (*wins)[0], r.desk[0]
	r.toggleDesktop()
	if w.visible || r.setDesk.Get() {
		t.Error("still shows")
	}
	r.toggleDesktop()
	if !w.visible {
		t.Error("still hidden")
	}
	if !r.bridge.onDesktop {
		t.Error("shows above the windows")
	}
	r.floatDeskWidget(d)
	if r.bridge.onDesktop {
		t.Error("still behind the windows")
	}
	if saved, _ := r.db.ListWidgets(); !saved[0].Floating {
		t.Error("floating is not saved")
	}

	// Refining replaces the widget in its place and keeps its state.
	w.report(`{"n":"7"}`, 0)
	r.h.Flush()
	r.setSource("another draft")
	r.refineDeskWidget(d)
	r.host.WebViews[0].EvalFunc = nil // nothing changed in the panel
	better := strings.Replace(testWidget, "Vote", "Vote now", 1)
	r.answer.Store("Sure:\n```html\n" + better + "\n```")
	r.runWorkbenchFollowup("say vote now")
	r.h.Flush()
	if body := r.lastBody.Load().(string); !strings.Contains(body, "say vote now") || !strings.Contains(body, "move the design review") {
		t.Errorf("refining sent %s", body)
	}
	if !strings.Contains(r.wbWebViewHTML, "&#34;7&#34;") {
		t.Error("the refined widget starts without its state")
	}
	r.clickPanel(t, "Update on Desktop")
	if len(r.desk) != 1 || d.Source != better || d.State != `{"n":"7"}` || !strings.Contains(page(t, w), "Vote now") {
		t.Fatalf("after the update: %+v", d.Widget)
	}

	tt := ui.NewTester(w.view, 340, 300)
	tt.Frame()
	tt.Move(100, 10)
	tt.Frame()
	if err := tt.Click("Remove"); err != nil {
		t.Fatal(err)
	}
	r.h.Flush()
	if saved, _ := r.db.ListWidgets(); len(saved) != 0 || len(r.desk) != 0 || !w.closed {
		t.Error("the widget is still there")
	}
	if _, err := os.Stat(w.web.Loaded[0]); !os.IsNotExist(err) {
		t.Error("its page is still there")
	}
}

func TestDesktopIsLimited(t *testing.T) {
	r, wins := newDeskRig(t)
	for range maxWebViewWidgets {
		r.clickPanel(t, "Pin to Desktop")
	}
	if len(*wins) != maxWebViewWidgets || !slices.Contains(r.host.Toasts, "The desktop is full") {
		t.Fatalf("%d windows, toasts = %q", len(*wins), r.host.Toasts)
	}
}

func TestLoadingAPageKeepsTheSavedState(t *testing.T) {
	r, wins := newDeskRig(t)
	(*wins)[0].report("", 300) // a page reports no state until the widget changes it
	r.h.Flush()
	if saved, _ := r.db.ListWidgets(); r.desk[0].State != `{"n":"1"}` || saved[0].State != `{"n":"1"}` {
		t.Fatalf("state = %q, saved %+v", r.desk[0].State, saved)
	}
}

func TestANewWidgetLeavesTheRefinedOneAlone(t *testing.T) {
	r, wins := newDeskRig(t)
	d := r.desk[0]
	r.refineDeskWidget(d)
	if r.currentOutput().deskTarget != d.ID {
		t.Fatal("nothing to refine")
	}
	r.answer.Store("<style></style><b>Other</b>")
	r.runWorkbenchAction(r.action(t, "magic-diagram"))
	r.h.Flush()
	r.clickPanel(t, "Pin to Desktop")
	if len(*wins) != 2 || d.Source != testWidget {
		t.Fatalf("%d windows, the refined widget is now %q", len(*wins), d.Source)
	}
}

func TestPinAfterFollowupKeepsWhatTheUserDid(t *testing.T) {
	r, _ := newDeskRig(t)
	d := r.desk[0]
	r.refineDeskWidget(d)
	r.host.WebViews[0].EvalFunc = reporting(`{"n":"8"}`, 0)
	r.runWorkbenchFollowup("bigger")
	r.h.Flush()
	r.host.WebViews[0].EvalFunc = reporting("", 0) // the new page is untouched
	r.clickPanel(t, "Update on Desktop")
	if d.State != `{"n":"8"}` {
		t.Fatalf("state = %q", d.State)
	}
}

func TestDesktopPageFollowsTheAppearance(t *testing.T) {
	r, wins := newDeskRig(t)
	w := (*wins)[0]
	draw := func() string {
		ui.NewTester(w.view, 340, 300).Frame()
		r.h.Flush()
		return page(t, w)
	}
	dark, loads := draw(), len(w.web.Loaded)
	draw()
	if len(w.web.Loaded) != loads {
		t.Error("draws load the page again")
	}
	r.host.Mode = "light"
	if light := draw(); light == dark || len(w.web.Loaded) != loads+1 {
		t.Errorf("the page stays dark, %d loads", len(w.web.Loaded)-loads)
	}
}
