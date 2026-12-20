//go:build darwin && cgo

package platform

/*
#cgo darwin CFLAGS: -fobjc-arc -x objective-c
#cgo darwin LDFLAGS: -framework Cocoa -framework ApplicationServices

#include <stdlib.h>
#include "bridge_darwin.h"
*/
import "C"

import (
	"context"
	"errors"
	"fmt"
	"os/exec"
	"strings"
	"sync"
	"unsafe"
)

type darwinBridge struct {
	mu             sync.RWMutex
	onMouseSelect  func(Point, bool, CapturedSelection)
	onClickOutside func()
}

var activeDarwin *darwinBridge
var activeMu sync.RWMutex

func newBridge() Bridge {
	b := &darwinBridge{}
	activeMu.Lock()
	activeDarwin = b
	activeMu.Unlock()
	return b
}

//export kotoGoOnMouseSelect
func kotoGoOnMouseSelect(x C.int, y C.int, upward C.bool, text *C.char, appName *C.char, bundleID *C.char, targetID C.uint64_t, writable C.bool) {
	activeMu.RLock()
	b := activeDarwin
	activeMu.RUnlock()
	if b == nil {
		return
	}
	b.mu.RLock()
	cb := b.onMouseSelect
	b.mu.RUnlock()
	if cb == nil {
		return
	}
	sel := CapturedSelection{
		TargetID: uint64(targetID),
		Writable: bool(writable),
	}
	if text != nil {
		sel.Text = C.GoString(text)
	}
	if appName != nil {
		sel.AppName = C.GoString(appName)
	}
	if bundleID != nil {
		sel.BundleID = C.GoString(bundleID)
	}
	cb(Point{X: int(x), Y: int(y)}, bool(upward), sel)
}

//export kotoGoOnClickOutside
func kotoGoOnClickOutside() {
	activeMu.RLock()
	b := activeDarwin
	activeMu.RUnlock()
	if b == nil {
		return
	}
	b.mu.RLock()
	cb := b.onClickOutside
	b.mu.RUnlock()
	if cb != nil {
		cb()
	}
}

func (b *darwinBridge) SupportsNative() bool { return true }

func (b *darwinBridge) CaptureSelection(allowClipboardFallback bool) CapturedSelection {
	raw := C.koto_capture_selection(C.bool(allowClipboardFallback))
	defer C.koto_free_selection(&raw)
	sel := CapturedSelection{
		TargetID: uint64(raw.target_id),
		Writable: bool(raw.writable),
	}
	if raw.text != nil {
		sel.Text = C.GoString(raw.text)
	}
	if raw.app_name != nil {
		sel.AppName = C.GoString(raw.app_name)
	}
	if raw.bundle_id != nil {
		sel.BundleID = C.GoString(raw.bundle_id)
	}
	return sel
}

func (b *darwinBridge) ReleaseTarget(targetID uint64) {
	C.koto_release_target(C.uint64_t(targetID))
}

func (b *darwinBridge) ReplaceText(targetID uint64, source, result string, undo bool) bool {
	cs := C.CString(source)
	cr := C.CString(result)
	defer C.free(unsafe.Pointer(cs))
	defer C.free(unsafe.Pointer(cr))
	return bool(C.koto_replace_text(C.uint64_t(targetID), cs, cr, C.bool(undo)))
}

func (b *darwinBridge) StartMouseMonitor(onSelect func(Point, bool, CapturedSelection), onClickOutside func()) bool {
	b.mu.Lock()
	b.onMouseSelect = onSelect
	b.onClickOutside = onClickOutside
	b.mu.Unlock()
	return bool(C.koto_start_mouse_monitor())
}

func (b *darwinBridge) StopMouseMonitor() {
	C.koto_stop_mouse_monitor()
	b.mu.Lock()
	b.onMouseSelect = nil
	b.onClickOutside = nil
	b.mu.Unlock()
}

func (b *darwinBridge) SetMouseMonitorEnabled(enabled bool) {
	C.koto_set_mouse_monitor_enabled(C.bool(enabled))
}

func (b *darwinBridge) SetIgnoredBundles(bundleIDs []string) {
	joined := strings.Join(bundleIDs, "\n")
	cs := C.CString(joined)
	defer C.free(unsafe.Pointer(cs))
	C.koto_set_ignored_bundles(cs)
}

func (b *darwinBridge) SetOverlayVisible(visible bool) {
	C.koto_set_overlay_visible(C.bool(visible))
}

func (b *darwinBridge) CursorPos() Point {
	var x, y C.int
	C.koto_cursor_pos(&x, &y)
	return Point{X: int(x), Y: int(y)}
}

func (b *darwinBridge) SetDesktopLevel(window uintptr, desktop bool) {
	C.koto_set_desktop_level(C.uintptr_t(window), C.bool(desktop))
}

func (b *darwinBridge) AccessibilityTrusted() bool {
	return bool(C.koto_accessibility_trusted())
}

func (b *darwinBridge) RequestAccessibility() {
	C.koto_request_accessibility()
}

func (b *darwinBridge) ScreenCaptureTrusted() bool {
	return bool(C.koto_screen_capture_trusted())
}

func (b *darwinBridge) RequestScreenCapture() {
	C.koto_request_screen_capture()
}

func (b *darwinBridge) ScanScreenOCR(localeA, localeB string) (string, error) {
	var ca, cb, cerr *C.char
	if localeA != "" {
		ca = C.CString(localeA)
		defer C.free(unsafe.Pointer(ca))
	}
	if localeB != "" {
		cb = C.CString(localeB)
		defer C.free(unsafe.Pointer(cb))
	}
	res := C.koto_scan_screen_ocr(ca, cb, &cerr)
	if cerr != nil {
		msg := C.GoString(cerr)
		C.free(unsafe.Pointer(cerr))
		return "", errors.New(msg)
	}
	if res == nil {
		return "", nil
	}
	out := C.GoString(res)
	C.free(unsafe.Pointer(res))
	return out, nil
}

func (b *darwinBridge) Speak(text, locale string) bool {
	ct := C.CString(text)
	defer C.free(unsafe.Pointer(ct))
	var cl *C.char
	if locale != "" {
		cl = C.CString(locale)
		defer C.free(unsafe.Pointer(cl))
	}
	return bool(C.koto_speak(ct, cl))
}

func (b *darwinBridge) StopSpeaking() {
	C.koto_stop_speaking()
}

func (b *darwinBridge) CreateCalendarEvent(ctx context.Context, title, startISO, endISO, notes string) (CalendarResult, error) {
	start, err := parseCalendarTime(startISO)
	if err != nil {
		return CalendarPending, err
	}
	end, err := parseCalendarTime(endISO)
	if err != nil {
		return CalendarPending, err
	}
	script := `on run argv
	set evTitle to item 1 of argv
	set startDate to current date
	set day of startDate to 1
	set year of startDate to (item 2 of argv as integer)
	set month of startDate to (item 3 of argv as integer)
	set day of startDate to (item 4 of argv as integer)
	set hours of startDate to (item 5 of argv as integer)
	set minutes of startDate to (item 6 of argv as integer)
	set seconds of startDate to (item 7 of argv as integer)
	set endDate to current date
	set day of endDate to 1
	set year of endDate to (item 8 of argv as integer)
	set month of endDate to (item 9 of argv as integer)
	set day of endDate to (item 10 of argv as integer)
	set hours of endDate to (item 11 of argv as integer)
	set minutes of endDate to (item 12 of argv as integer)
	set seconds of endDate to (item 13 of argv as integer)
	set evNotes to item 14 of argv
	tell application "Calendar"
		tell (first calendar whose writable is true)
			make new event at end with properties {summary:evTitle, start date:startDate, end date:endDate, description:evNotes}
		end tell
	end tell
end run`
	args := []string{"-e", script, title}
	args = append(args, start[:]...)
	args = append(args, end[:]...)
	args = append(args, notes)
	out, err := exec.CommandContext(ctx, "osascript", args...).CombinedOutput()
	if err != nil {
		if msg := strings.TrimSpace(string(out)); msg != "" {
			return CalendarPending, fmt.Errorf("calendar: %s", msg)
		}
		return CalendarPending, fmt.Errorf("calendar: %w", err)
	}
	return CalendarAdded, nil
}

func (b *darwinBridge) OpenPath(path string, line int) error {
	path, err := resolvePath(path)
	if err != nil {
		return err
	}
	cmd := exec.Command("open", path)
	if line > 0 {
		if codePath, err := exec.LookPath("code"); err == nil {
			cmd = exec.Command(codePath, "--goto", fmt.Sprintf("%s:%d", path, line))
		}
	}
	if out, err := cmd.CombinedOutput(); err != nil {
		if msg := strings.TrimSpace(string(out)); msg != "" {
			return errors.New(msg)
		}
		return err
	}
	return nil
}
