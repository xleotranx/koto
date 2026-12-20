package proactive

import (
	"context"
	"errors"
	"fmt"
	"math"
	"os"
	"slices"
	"strings"
	"time"

	"koto/internal/contract/proactive"
	"koto/internal/llm"
	"koto/internal/magicink"
	"koto/internal/store"
	"koto/internal/widgetdata"

	"github.com/xleotranx/hako/miniapp"
	"github.com/xleotranx/wada-kit/contract/shell"
	"github.com/xleotranx/wada-kit/kernel"
	"github.com/xleotranx/wada-kit/native"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
)

const (
	maxDesktopWidgets = 24 // native OpenUI widgets are lightweight
	maxWebViewWidgets = 8  // legacy HTML widgets each own a WebView
	deskWidth         = 340
	deskBar           = 30
	deskMaxHeight     = 640
	deskSaveDelay     = 400 * time.Millisecond
	deskWatchInterval = 5 * time.Second
)

// deskWidget is a widget on the desktop.
type deskWidget struct {
	store.Widget
	win        proactive.DesktopWindow
	web        shell.WebView
	app        *miniapp.App
	host       *widgetHost
	watchScope *kernel.Scope
	watchFP    string
	revision   string
	dark       bool // how its page was drawn
	fit        bool // takes the height its page reports next
	moved      bool // its place is not saved yet
	stateDirty bool // its state is not saved yet
	saveTask   kernel.Task
	stateTask  kernel.Task
}

// restoreDesktop puts the pinned widgets back where they were.
func (p *Plugin) restoreDesktop() {
	list, err := p.db.ListWidgets()
	if err != nil {
		p.deskError("Couldn't load the desktop widgets", err)
		return
	}
	for _, w := range list {
		// The display it was on may be gone.
		w.Bounds.X, w.Bounds.Y = clampToDisplay(w.Bounds.X, w.Bounds.Y, w.Bounds.W, w.Bounds.H)
		if err := p.openDeskWidget(w, false); err != nil {
			p.deskError("Couldn't show "+w.Title, err)
		}
	}
}

func (p *Plugin) deskError(title string, err error) {
	p.host.Toast(ui.Toast{Title: title, Description: err.Error(), Type: native.ToastError})
}

func (p *Plugin) openDeskWidget(w store.Widget, fit bool) error {
	if w.Format == "" {
		if isOpenUISource(w.Source) {
			w.Format = "openui"
		} else {
			w.Format = "html"
		}
	}
	d := &deskWidget{Widget: w, fit: fit}
	win, err := p.openDesk(w.Title, w.Bounds, func(c *ui.Context) { p.deskView(c, d) })
	if err != nil {
		return err
	}
	d.win = win
	win.OnMove(func() { p.deskMoved(d) })
	if w.Format != "openui" {
		d.web = win.Web()
		if d.web == nil {
			win.Close()
			return errors.New("couldn't open the widget web view")
		}
	}
	p.desk = append(p.desk, d)
	if w.Format == "openui" {
		d.host = p.newDeskHost(d)
		d.app = miniapp.New(d.host, decodeWidgetState(w.State))
		d.app.SetProgram(w.Source, false)
		p.startDeskWatcher(d)
	} else {
		d.web.OnChange(func() { p.ctx.Post(func() { p.readDeskPage(d) }) })
		p.loadDeskPage(d)
	}
	if p.setDesk.Get() {
		p.showDeskWidget(d)
	}
	return nil
}

func (p *Plugin) startDeskWatcher(d *deskWidget) {
	if d.watchScope != nil {
		d.watchScope.Dispose()
		d.watchScope = nil
	}
	if !d.Watch || (strings.TrimSpace(d.Folder) == "" && strings.TrimSpace(d.DataFile) == "") {
		return
	}
	binding := widgetdata.Binding{Folder: d.Folder, DataFile: d.DataFile}
	if fp, err := widgetdata.FingerprintCached(binding); err == nil {
		d.watchFP = fp
	}
	scope := p.ctx.NewScope()
	d.watchScope = scope
	scope.Spawn(func(ctx context.Context) {
		ticker := time.NewTicker(deskWatchInterval)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				fp, err := widgetdata.FingerprintCached(binding)
				if err != nil || fp == "" {
					continue
				}
				scope.Post(func() {
					if !slices.Contains(p.desk, d) || d.app == nil || fp == d.watchFP {
						return
					}
					d.watchFP = fp
					d.app.Refresh()
					if d.win != nil {
						d.win.Invalidate()
					}
				})
			}
		}
	})
}

func (p *Plugin) showDeskWidget(d *deskWidget) {
	d.win.Show()
	p.bridge.SetDesktopLevel(d.win.Handle(), !d.Floating)
}

func (p *Plugin) loadDeskPage(d *deskWidget) {
	if d.web == nil {
		return
	}
	d.dark = p.isDark()
	path, err := p.writeMagicInkFile("desktop-"+d.ID+".html", magicink.RenderWidget("", d.Source, d.dark, d.State))
	if err == nil {
		err = d.web.LoadFile(path)
	}
	if err != nil {
		p.deskError("Couldn't show "+d.Title, err)
	}
}

// readDeskPage saves what the widget reported, and gives a new one the height
// it needs.
func (p *Plugin) readDeskPage(d *deskWidget) {
	if !slices.Contains(p.desk, d) {
		return
	}
	if d.web == nil {
		return
	}
	web := d.web
	kernel.Go(p.ctx, &d.stateTask, func(ctx context.Context) (widgetReport, error) {
		return readWidgetReport(ctx, web)
	}, func(r widgetReport, err error) {
		if err != nil || !slices.Contains(p.desk, d) {
			return
		}
		if d.fit && r.height > 0 {
			d.fit = false
			b := d.win.Bounds()
			b.H = min(max(r.height+deskBar, 100), deskMaxHeight)
			b.X, b.Y = clampToDisplay(b.X, b.Y, b.W, b.H)
			d.win.SetBounds(b)
		}
		if r.state != "" && r.state != d.State {
			d.State = r.state
			p.saveDeskWidget(d)
		}
	})
}

type widgetReport struct {
	state  string // "" when the widget changed nothing
	height int
}

// readWidgetReport asks a page RenderWidget made for what its widget reported.
func readWidgetReport(ctx context.Context, web shell.WebView) (widgetReport, error) {
	ctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	v, err := web.Eval(ctx, magicink.PageState)
	if err != nil {
		return widgetReport{}, err
	}
	m, _ := v.(map[string]any)
	state, _ := m["state"].(string)
	height, _ := m["height"].(float64)
	return widgetReport{state: state, height: int(height)}, nil
}

// readWidgetState returns what the user did in the widget web shows, or "".
func readWidgetState(ctx context.Context, web shell.WebView) string {
	r, err := readWidgetReport(ctx, web)
	if err != nil {
		return "" // the widget starts afresh
	}
	return r.state
}

func (p *Plugin) saveDeskWidget(d *deskWidget) {
	if err := p.db.SaveWidget(d.Widget); err != nil {
		p.deskError("Couldn't save "+d.Title, err)
		return
	}
	d.stateDirty = false
}

// deskMoved saves the place of d once it stops moving.
func (p *Plugin) deskMoved(d *deskWidget) {
	if !slices.Contains(p.desk, d) {
		return
	}
	d.moved = true
	kernel.Go(p.ctx, &d.saveTask, func(ctx context.Context) (struct{}, error) {
		select {
		case <-ctx.Done():
		case <-time.After(deskSaveDelay):
		}
		return struct{}{}, ctx.Err()
	}, func(_ struct{}, err error) {
		if err == nil {
			p.flushDeskWidget(d)
		}
	})
}

func (p *Plugin) flushDeskWidget(d *deskWidget) {
	if (!d.moved && !d.stateDirty) || !slices.Contains(p.desk, d) {
		return
	}
	if d.moved {
		d.moved = false
		d.Bounds = d.win.Bounds()
	}
	p.saveDeskWidget(d)
}

func (p *Plugin) applyFloatingTheme(c *ui.Context) native.Palette {
	c.SetTheme(native.Theme(p.isDark()))
	return native.PaletteFor(c)
}

func clampToDisplay(x, y, w, h int) (int, int) {
	if !mygo.App.IsReady() {
		return x, y
	}
	disp := mygo.Screen.DisplayNearestPoint(mygo.Point{X: x, Y: y})
	wa := disp.WorkArea
	if wa.Width <= 0 || wa.Height <= 0 {
		return x, y
	}
	if x+w > wa.X+wa.Width-8 {
		x = wa.X + wa.Width - w - 8
	}
	if x < wa.X+8 {
		x = wa.X + 8
	}
	if y+h > wa.Y+wa.Height-8 {
		y = wa.Y + wa.Height - h - 8
	}
	if y < wa.Y+8 {
		y = wa.Y + 8
	}
	return x, y
}

func (p *Plugin) closeDesktop() {
	for _, d := range p.desk {
		p.flushDeskWidget(d)
		if d.watchScope != nil {
			d.watchScope.Dispose()
			d.watchScope = nil
		}
		if d.host != nil {
			d.host.dispose()
			d.host = nil
		}
		d.win.Close()
	}
	p.desk = nil
}

func (p *Plugin) countWebViewWidgets() int {
	n := 0
	for _, d := range p.desk {
		if d.Format != "openui" {
			n++
		}
	}
	return n
}

// pinWidget puts a widget on the desktop, as the user left it in web or wbApp,
// or in its earlier versions, which left state. target is the desktop widget
// that was opened for refining, which it replaces.
func (p *Plugin) pinWidget(title, source, input, state, target string, web shell.WebView) {
	if p.wbFormat == "openui" && p.wbApp != nil {
		state = encodeWidgetState(p.wbApp.State())
		i := slices.IndexFunc(p.desk, func(d *deskWidget) bool { return d.ID == target })
		if i < 0 && len(p.desk) >= maxDesktopWidgets {
			p.host.Toast(ui.Toast{Title: "The desktop is full", Description: fmt.Sprintf("Remove one of its %d widgets first.", maxDesktopWidgets), Type: native.ToastError})
			return
		}
		folder := strings.TrimSpace(p.deskFolderDraft)
		dataFile := strings.TrimSpace(p.deskFileDraft)
		watch := p.deskWatchDraft
		if i >= 0 {
			d := p.desk[i]
			d.Title, d.Source, d.Format, d.fit = title, source, "openui", true
			d.Folder, d.DataFile, d.Watch = folder, dataFile, watch
			d.State = state
			if d.host == nil {
				d.host = p.newDeskHost(d)
			}
			d.app = miniapp.New(d.host, decodeWidgetState(d.State))
			d.app.SetProgram(source, false)
			p.startDeskWatcher(d)
			p.saveDeskWidget(d)
			p.setDeskVisible(true)
			p.host.Toast(ui.Toast{Title: "Desktop widget updated", Description: d.Title, Type: native.ToastSuccess})
			return
		}
		w := store.Widget{
			ID: fmt.Sprintf("w-%d", time.Now().UnixNano()), Title: title, Source: source, Input: input, State: state,
			Format: "openui", Folder: folder, DataFile: dataFile, Watch: watch,
			Bounds: p.nextDeskPlace(),
		}
		if err := p.openDeskWidget(w, true); err != nil {
			p.deskError("Couldn't pin "+title, err)
			return
		}
		p.saveDeskWidget(p.desk[len(p.desk)-1])
		p.setDeskVisible(true)
		p.host.Toast(ui.Toast{Title: "Pinned to the desktop", Description: title, Type: native.ToastSuccess})
		return
	}

	if p.pinTask.Running() {
		return
	}
	kernel.Go(p.ctx, &p.pinTask, func(ctx context.Context) (string, error) {
		return readWidgetState(ctx, web), nil
	}, func(latest string, _ error) {
		if latest != "" {
			state = latest
		}
		i := slices.IndexFunc(p.desk, func(d *deskWidget) bool { return d.ID == target })
		if i < 0 && p.countWebViewWidgets() >= maxWebViewWidgets {
			p.host.Toast(ui.Toast{Title: "The desktop is full", Description: fmt.Sprintf("Remove one of its %d HTML widgets first.", maxWebViewWidgets), Type: native.ToastError})
			return
		}
		if i >= 0 {
			d := p.desk[i]
			d.Source, d.Format, d.fit = source, "html", true
			if state != "" {
				d.State = state
			}
			p.saveDeskWidget(d)
			p.loadDeskPage(d)
			p.setDeskVisible(true)
			p.host.Toast(ui.Toast{Title: "Desktop widget updated", Description: d.Title, Type: native.ToastSuccess})
			return
		}
		w := store.Widget{
			ID: fmt.Sprintf("w-%d", time.Now().UnixNano()), Title: title, Source: source, Input: input, State: state,
			Format: "html",
			Bounds: p.nextDeskPlace(),
		}
		if err := p.openDeskWidget(w, true); err != nil {
			p.deskError("Couldn't pin "+title, err)
			return
		}
		p.saveDeskWidget(p.desk[len(p.desk)-1])
		p.setDeskVisible(true)
		p.host.Toast(ui.Toast{Title: "Pinned to the desktop", Description: title, Type: native.ToastSuccess})
	})
}

// nextDeskPlace is at the top right of the display with the pointer, stepping
// down and left for each widget there is.
func (p *Plugin) nextDeskPlace() proactive.DesktopBounds {
	b := proactive.DesktopBounds{W: deskWidth, H: 240}
	step := 24 + 36*len(p.desk)
	if mygo.App.IsReady() {
		at := p.bridge.CursorPos()
		area := mygo.Screen.DisplayNearestPoint(mygo.Point{X: at.X, Y: at.Y}).WorkArea
		b.X, b.Y = area.X+area.Width-b.W-step, area.Y+step
	}
	return b
}

func (p *Plugin) setDeskVisible(visible bool) {
	_ = p.setDesk.Set(visible)
	for _, d := range p.desk {
		if visible {
			p.showDeskWidget(d)
		} else {
			d.win.Hide()
		}
	}
}

func (p *Plugin) toggleDesktop() {
	if len(p.desk) == 0 {
		p.host.Toast(ui.Toast{Title: "No desktop widgets yet", Description: "Build a Magic Ink widget, then pin it.", Type: native.ToastInfo})
		return
	}
	p.setDeskVisible(!p.setDesk.Get())
}

func (p *Plugin) floatDeskWidget(d *deskWidget) {
	d.Floating = !d.Floating
	p.saveDeskWidget(d)
	p.showDeskWidget(d)
	d.win.Invalidate()
}

func (p *Plugin) pickDeskBinding(folder bool) {
	opts := mygo.OpenDialogOptions{
		Directory: folder,
		Title:     "Choose a folder to watch",
	}
	if !folder {
		opts.Title = "Choose a data file"
		opts.Filters = []mygo.FileFilter{{Name: "Data files", Extensions: []string{"csv", "tsv", "json", "md", "markdown"}}}
	}
	openFn := mygo.Dialog.Open
	if p.openDialog != nil {
		openFn = p.openDialog
	}
	kernel.Go(p.ctx, &p.pickTask, func(context.Context) ([]string, error) {
		return openFn(opts)
	}, func(paths []string, err error) {
		if err != nil {
			p.deskError("Couldn't open picker", err)
			return
		}
		if len(paths) == 0 {
			return
		}
		if folder {
			p.deskFolderDraft = paths[0]
		} else {
			p.deskFileDraft = paths[0]
		}
	})
}

func (p *Plugin) openDeskData(d *deskWidget) {
	target := strings.TrimSpace(d.DataFile)
	if target == "" {
		target = strings.TrimSpace(d.Folder)
	}
	if target == "" {
		return
	}
	kernel.Go(p.ctx, &p.openTask, func(context.Context) (struct{}, error) {
		return struct{}{}, p.bridge.OpenPath(target, 0)
	}, func(_ struct{}, err error) {
		if err != nil {
			p.deskError("Couldn't open data", err)
		}
	})
}

func (p *Plugin) removeDeskWidget(d *deskWidget) {
	p.desk = slices.DeleteFunc(p.desk, func(o *deskWidget) bool { return o == d })
	if d.watchScope != nil {
		d.watchScope.Dispose()
		d.watchScope = nil
	}
	if d.host != nil {
		d.host.dispose()
		d.host = nil
	}
	if err := p.db.DeleteWidget(d.ID); err != nil {
		p.deskError("Couldn't remove "+d.Title, err)
	}
	if path, err := p.magicInkPath("desktop-" + d.ID + ".html"); err == nil {
		_ = os.Remove(path)
	}
	// Its own view asked for this, and is still drawing.
	p.ctx.Post(d.win.Close)
}

// refineDeskWidget opens d in the panel, where a follow-up changes it and Pin
// puts the result back in its place.
func (p *Plugin) refineDeskWidget(d *deskWidget) {
	p.setSource(d.Input)
	act, _ := p.findAction("magic-widget")
	p.selectedAction, p.activeTitle, p.activeKind = "magic-widget", d.Title, proactive.ActionMagicInk
	p.outputText = d.Source
	p.viewSource = false
	p.deskTarget = d.ID
	p.deskFolderDraft = d.Folder
	p.deskFileDraft = d.DataFile
	p.deskWatchDraft = d.Watch
	if d.Format == "openui" {
		state := d.State
		if d.app != nil {
			if s := encodeWidgetState(d.app.State()); s != "" {
				state = s
			}
		}
		p.wbFormat = "openui"
		p.wbWidget = d.Source
		p.wbState = state
		p.wbAppHeight = 0
		p.wbApp = miniapp.New(p.newWorkbenchHost(), decodeWidgetState(state))
		p.wbApp.SetProgram(d.Source, false)
		p.showTab(tabRun)
		return
	}
	input := d.Input
	if strings.TrimSpace(input) == "" {
		input = d.Title
	}
	p.conversation = append(
		BuildMessages(BuildSystemPrompt(act, "Koto", time.Now().Format("2006-01-02")), input, nil),
		llm.Message{Role: "assistant", Content: d.Source})
	p.renderWorkbenchMagicInk("", d.Source, d.State)
	p.showTab(tabRun)
}

func (p *Plugin) deskView(c *ui.Context, d *deskWidget) {
	pal := p.applyFloatingTheme(c)
	if d.app == nil && d.dark != p.isDark() {
		d.dark = p.isDark()
		p.ctx.Post(func() {
			if slices.Contains(p.desk, d) {
				p.loadDeskPage(d)
			}
		})
	}
	root := ui.Column(c).Fill().Background(pal.PanelBg).Border(1, pal.Hairline).Radius(16)
	hovered := root.Hovered()
	root.Children(func() {
		ui.Row(c).FillWidth().Height(deskBar).Shrink(0).Padding(0, 6, 0, 14).Gap(2).AlignItems(ui.Center).DragWindow().Children(func() {
			ui.Text(c, d.Title).FontSize(11.5).FontWeight(600).TextColor(pal.Muted).SingleLine().Width(0).Grow(1)
			if !hovered {
				return
			}
			if d.app != nil && (strings.TrimSpace(d.Folder) != "" || strings.TrimSpace(d.DataFile) != "") {
				c.Key("desk:open-data")
				iconButton(c, pal, "Open data", iconLink(), native.ButtonGhost, func() {
					p.openDeskData(d)
				})
				c.Key("desk:refresh")
				iconButton(c, pal, "Refresh", iconExpand(), native.ButtonGhost, func() {
					d.app.Refresh()
					if d.win != nil {
						d.win.Invalidate()
					}
				})
				c.Key("desk:watch")
				watchLbl := "Watch files"
				if d.Watch {
					watchLbl = "Stop watching"
				}
				wBtn := iconButton(c, pal, watchLbl, iconZap(), native.ButtonGhost, func() {
					d.Watch = !d.Watch
					p.saveDeskWidget(d)
					p.startDeskWatcher(d)
				})
				if d.Watch {
					wBtn.TextColor(pal.Orange)
				}
			}
			c.Key("desk:refine")
			iconButton(c, pal, "Refine", iconPen(), native.ButtonGhost, func() { p.refineDeskWidget(d) })
			c.Key("desk:float")
			label := "Keep on Top"
			if d.Floating {
				label = "Put Behind Windows"
			}
			float := iconButton(c, pal, label, iconPin(), native.ButtonGhost, func() { p.floatDeskWidget(d) })
			if d.Floating {
				float.TextColor(pal.Orange)
			}
			c.Key("desk:remove")
			iconButton(c, pal, "Remove", iconClose(), native.ButtonGhost, func() { p.removeDeskWidget(d) })
		})
		if d.app != nil {
			c.Key("desk:openui")
			ui.Box(c).FillWidth().Grow(1).MinHeight(0).Children(func() {
				d.app.View(c, func(h float32) {
					if d.fit && h > 0 && d.win != nil {
						d.fit = false
						b := d.win.Bounds()
						b.H = min(max(int(math.Ceil(float64(h)))+deskBar, 140), deskMaxHeight)
						b.X, b.Y = clampToDisplay(b.X, b.Y, b.W, b.H)
						p.ctx.Post(func() {
							if slices.Contains(p.desk, d) && d.win != nil {
								d.win.SetBounds(b)
							}
						})
					}
				})
			})
		} else if d.web != nil { // the first frame may come before the window is returned
			c.Key("desk:web")
			d.web.Show(c).FillWidth().Grow(1).MinHeight(0)
		}
	})
}
