// Package platform isolates native OS capabilities (selection capture, safe
// in-place text replacement, global mouse selection events, OCR, speech, and
// OS actions) behind a testable interface with non-darwin/no-cgo stubs.
package platform

import "context"

// Point represents a screen coordinate in display points (top-left origin).
type Point struct {
	X int
	Y int
}

// CapturedSelection holds text and source metadata from the active application.
type CapturedSelection struct {
	Text     string
	AppName  string
	BundleID string
	Writable bool
	TargetID uint64
}

type CalendarResult int

const (
	CalendarPending CalendarResult = iota
	CalendarAdded
	CalendarImportOpened
)

// Bridge abstracts native OS interactions so tests can use a fake implementation.
type Bridge interface {
	SupportsNative() bool
	CaptureSelection(allowClipboardFallback bool) CapturedSelection
	ReleaseTarget(targetID uint64)
	ReplaceText(targetID uint64, source, result string, undo bool) bool

	// StartMouseMonitor reports selections made with the mouse. upward says the
	// drag ended above where it began, so the selection lies below pt.
	StartMouseMonitor(onSelect func(pt Point, upward bool, sel CapturedSelection), onClickOutside func()) bool
	StopMouseMonitor()
	SetMouseMonitorEnabled(enabled bool)
	SetIgnoredBundles(bundleIDs []string)
	SetOverlayVisible(visible bool)
	CursorPos() Point
	// SetDesktopLevel puts the native window behind the windows of all apps,
	// on the desktop, or above them. Call it on the main thread, after each
	// time the window is shown.
	SetDesktopLevel(window uintptr, desktop bool)

	AccessibilityTrusted() bool
	RequestAccessibility()
	ScreenCaptureTrusted() bool
	RequestScreenCapture()

	ScanScreenOCR(localeA, localeB string) (string, error)
	Speak(text, locale string) bool
	StopSpeaking()

	CreateCalendarEvent(ctx context.Context, title, startISO, endISO, notes string) (CalendarResult, error)
	// OpenPath opens a local file and waits until it was handed to an app, so
	// call it off the UI thread.
	OpenPath(path string, line int) error
}

// Default returns the native OS bridge on macOS CGo builds, or a no-op stub.
func Default() Bridge {
	return newBridge()
}
