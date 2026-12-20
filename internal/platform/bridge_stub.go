//go:build (!darwin || !cgo) && !windows

package platform

import (
	"context"
	"errors"
)

type stubBridge struct{}

func newBridge() Bridge { return stubBridge{} }

func (stubBridge) SupportsNative() bool                                                { return false }
func (stubBridge) CaptureSelection(bool) CapturedSelection                             { return CapturedSelection{} }
func (stubBridge) ReleaseTarget(uint64)                                                {}
func (stubBridge) ReplaceText(uint64, string, string, bool) bool                       { return false }
func (stubBridge) StartMouseMonitor(func(Point, bool, CapturedSelection), func()) bool { return false }
func (stubBridge) StopMouseMonitor()                                                   {}
func (stubBridge) SetMouseMonitorEnabled(bool)                                         {}
func (stubBridge) SetIgnoredBundles([]string)                                          {}
func (stubBridge) SetOverlayVisible(bool)                                              {}
func (stubBridge) CursorPos() Point                                                    { return Point{} }
func (stubBridge) SetDesktopLevel(uintptr, bool)                                       {}
func (stubBridge) AccessibilityTrusted() bool                                          { return false }
func (stubBridge) RequestAccessibility()                                               {}
func (stubBridge) ScreenCaptureTrusted() bool                                          { return false }
func (stubBridge) RequestScreenCapture()                                               {}
func (stubBridge) ScanScreenOCR(string, string) (string, error) {
	return "", errors.New("OCR unavailable")
}
func (stubBridge) Speak(string, string) bool { return false }
func (stubBridge) StopSpeaking()             {}
func (stubBridge) CreateCalendarEvent(context.Context, string, string, string, string) (CalendarResult, error) {
	return CalendarPending, errors.New("Calendar unavailable")
}
func (stubBridge) OpenPath(string, int) error { return errors.New("OpenPath unavailable") }
