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
	"unsafe"
)

type darwinBridge struct{}

func newBridge() Bridge { return &darwinBridge{} }

func (b *darwinBridge) SupportsNative() bool { return true }

func (b *darwinBridge) CursorPos() Point {
	var x, y C.int
	C.koto_cursor_pos(&x, &y)
	return Point{X: int(x), Y: int(y)}
}

func (b *darwinBridge) SetDesktopLevel(window uintptr, desktop bool) {
	C.koto_set_desktop_level(C.uintptr_t(window), C.bool(desktop))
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

func (b *darwinBridge) CreateCalendarEvent(ctx context.Context, title, startISO, endISO, notes string) error {
	start, err := parseCalendarTime(startISO)
	if err != nil {
		return err
	}
	end, err := parseCalendarTime(endISO)
	if err != nil {
		return err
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
			return fmt.Errorf("calendar: %s", msg)
		}
		return fmt.Errorf("calendar: %w", err)
	}
	return nil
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
