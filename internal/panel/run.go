// Package panel starts the wada-kit shell in a nonactivating native panel.
// The v0.6.0 shell.Run bootstrap hardcodes a titled window and keeps its
// SQLite and WebView adapters private. Adapted here under the adjacent LICENSE.
package panel

import (
	"context"
	"errors"
	"log"
	"os"
	"path/filepath"
	"runtime"
	"time"

	"github.com/xleotranx/wada-kit/contract/shell"
	"github.com/xleotranx/wada-kit/kernel"
	"github.com/xleotranx/wada-kit/native"
	kit "github.com/xleotranx/wada-kit/shell"
	"koto/internal/contract/proactive"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
)

// Run builds plugins with a window sizing callback owned by the main thread.
func Run(plugins func(*mygo.Window, func(int, int)) []kernel.Factory) {
	env := func(name string) string { return os.Getenv("KOTO_" + name) }
	store := &appStore{Store: &memoryStore{}}
	var storeErr error
	var db *sqliteStore
	dir, err := dataDir("koto", env("DATA_DIR"))
	if err != nil {
		storeErr, dir = err, ""
	} else if db, err = openStore(filepath.Join(dir, "settings.db")); err != nil {
		storeErr = err
	} else {
		store.Store = db
	}

	mygo.App.WhenReady(func() {
		var s *kit.Shell
		isPopup := func() bool {
			if s == nil {
				return true
			}
			if host, ok := kernel.Use(s.Kernel, shell.HostKey); ok {
				return host.Page() == "proactive.workbench"
			}
			return true
		}
		win := mygo.NewWindow(mygo.WindowOptions{
			Title: "Koto", Width: proactive.CompactPanelWidth, Height: 340, MinWidth: proactive.CompactPanelWidth, MinHeight: 160,
			Panel: true, Frameless: true, Transparent: true, CornerRadius: 16,
			AlwaysOnTop: true, DisableResize: false,
			Hidden: mygo.App.WasOpenedAtLogin() && env("CAPTURE") == "",
			Content: ui.View(func(c *ui.Context) {
				if isPopup() {
					// Clip wada-kit/shell's 40px top strip and 8px outer gutter so the
					// Whisper Sheet fills the popup window edge-to-edge.
					ui.Box(c).Fill().Clip().Children(func() {
						ui.Box(c).Absolute().Top(-40).Left(-8).Right(-8).Bottom(-8).Children(func() {
							s.View(c)
						})
					})
					return
				}
				s.View(c)
			}),
		})
		var err error
		// The app is ready here, so WhenReady runs a closure on the main
		// thread without drawing a frame; the kernel asks for frames itself.
		s, err = kit.New(kit.Options{Name: "Koto", Menus: []string{"File", "Actions", "View", "Help"}, Post: mygo.App.WhenReady, Invalidate: win.Invalidate,
			Store: store, Strict: env("STRICT") == "1",
			SetTitle: win.SetTitle, SetMenu: mygo.App.SetMenu, SetTheme: mygo.Theme.SetSource,
			SetVibrancy: func(on bool) {
				if on {
					mat := mygo.VibrancyUnderWindow
					if runtime.GOOS == "windows" {
						mat = mygo.VibrancyAcrylic
					}
					win.SetVibrancy(mat)
				} else {
					win.SetVibrancy(mygo.VibrancyNone)
				}
			},
			Notify: notifier(func() *kernel.Kernel { return s.Kernel }), Clipboard: readClipboard, DataDir: dir, Foreground: func() bool { return win.IsVisible() && !win.IsMinimized() && win.IsFocused() },
			NewWebView: func() (shell.WebView, error) { return newWebPage(win) },
			Capture:    func() ([]byte, error) { return win.CapturePage() },
			BindGlobal: mygo.GlobalShortcut.Register, UnbindGlobal: mygo.GlobalShortcut.Unregister,
			SetHidden: func(hidden bool) {
				if hidden {
					win.Hide()
					return
				}
				win.Show()
				win.Focus()
			},
		}, plugins(win, fitWindow(win))...)
		if err != nil {
			log.Fatal(err)
		}
		mygo.App.OnNotificationClick(func(id string) {
			win.Update(func() {
				if win.IsMinimized() {
					win.Restore()
				}
				win.Show()
				win.Focus()
				s.NoticeClicked(id)
			})
		})
		// What the user sees in the app doesn't wait in Notification Center.
		mygo.App.OnDidBecomeActive(mygo.ClearNotifications)
		if err := s.Start(); err != nil {
			log.Fatal(err)
		}
		if !store.hasBackdrop {
			if host, ok := kernel.Use(s.Kernel, shell.HostKey); ok {
				host.SetBackdrop("frosted")
			}
		}
		if store.loadErr != nil {
			storeErr = store.loadErr
		}
		if storeErr != nil {
			host, _ := kernel.Use(s.Kernel, shell.HostKey)
			host.Toast(ui.Toast{Title: "Settings won't be saved", Description: storeErr.Error(), Type: native.ToastError})
		}
		closed := false
		shutdown := func() {
			if closed {
				return
			}
			closed = true
			ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
			defer cancel()
			if err := s.Close(ctx); err != nil {
				log.Printf("shutdown: %v", err)
			}
			if db != nil {
				db.Close()
			}
		}
		quitting := false
		mygo.App.OnBeforeQuit(func(*mygo.QuitEvent) { quitting = true })
		mygo.App.OnQuitCanceled(func() { quitting = false })
		win.OnClose(func(e *mygo.CloseEvent) {
			if !quitting {
				e.PreventDefault()
				win.Hide()
			}
		})
		win.OnBlur(func() {
			if env("CAPTURE") == "" && isPopup() && win.IsVisible() {
				win.Hide()
			}
		})
		mygo.App.OnActivate(func(bool) { win.Show(); win.Focus() })
		win.OnClosed(shutdown)
		mygo.App.OnQuit(shutdown)
		if mode := env("APPEARANCE"); mode == "light" || mode == "dark" {
			mygo.Theme.SetSource(mygo.ThemeSource(mode)) // for captures; not saved
		}
		if out := env("CAPTURE"); out != "" {
			wait := 4 * time.Second
			if d, err := time.ParseDuration(env("CAPTURE_WAIT")); err == nil {
				wait = d
			}
			win.OnReadyToShow(func() {
				time.AfterFunc(wait, func() {
					win.Update(func() {
						if png, err := win.CapturePage(); err == nil {
							os.WriteFile(out, png, 0o644)
						} else {
							log.Printf("capture: %v", err)
						}
						mygo.App.Exit(0)
					})
				})
			})
		}
	})
	if err := mygo.App.Run(); err != nil {
		log.Fatal(err)
	}
}

// readClipboard reads local files, or else an image, off the clipboard.
func readClipboard() shell.Clipboard {
	if files, err := mygo.Clipboard.ReadFiles(); err == nil && len(files) > 0 {
		return shell.Clipboard{Files: files}
	}
	return shell.Clipboard{PNG: mygo.Clipboard.ReadImage()}
}

// notifier shows notices through the system, or is nil where it can't (on
// macOS, an app run with `go run` instead of from a bundle).
func notifier(owner func() *kernel.Kernel) func(shell.Notice) {
	if !mygo.NotificationsSupported() {
		return nil
	}
	return func(n shell.Notice) {
		// The first one may wait for the user to allow notifications; the
		// context ends that wait when Koto quits.
		kernel.Go(owner(), new(kernel.Task), func(ctx context.Context) (struct{}, error) {
			err := mygo.NewNotification(mygo.NotificationOptions{
				ID: n.ID, Title: n.Title, Subtitle: n.Subtitle, Body: n.Body, Group: n.ID,
			}).ShowContext(ctx)
			return struct{}{}, err
		}, func(_ struct{}, err error) {
			if err != nil && !errors.Is(err, mygo.ErrNotificationsDenied) {
				log.Printf("notification: %v", err)
			}
		})
	}
}

// Coalesce layout requests and move only as far as needed to keep the
// panel inside its current display. Never resize inside a render pass.
func fitWindow(win *mygo.Window) func(int, int) {
	var width, height int
	pending := false
	return func(w, h int) {
		if width == w && height == h {
			return
		}
		width, height = w, h
		if pending {
			return
		}
		pending = true
		win.Update(func() {
			pending = false
			b := win.ContentBounds()
			area := mygo.Screen.DisplayNearestPoint(mygo.Point{X: b.X + b.Width/2, Y: b.Y + b.Height/2}).WorkArea
			if area.Width <= 0 || area.Height <= 0 {
				return
			}
			next := fitBounds(b, area, width, height)
			if next != b {
				win.SetContentBounds(next)
			}
		})
	}
}

func fitBounds(b, area mygo.Rectangle, w, h int) mygo.Rectangle {
	w = min(w, area.Width)
	h = min(h, area.Height)
	b.X = max(area.X, min(b.X+(b.Width-w)/2, area.X+area.Width-w))
	b.Y = max(area.Y, min(b.Y, area.Y+area.Height-h))
	b.Width, b.Height = w, h
	return b
}
