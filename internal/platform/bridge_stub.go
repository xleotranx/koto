//go:build !darwin || !cgo

package platform

import (
	"context"
	"errors"
)

type stubBridge struct{}

func newBridge() Bridge { return stubBridge{} }

func (stubBridge) SupportsNative() bool          { return false }
func (stubBridge) CursorPos() Point              { return Point{} }
func (stubBridge) SetDesktopLevel(uintptr, bool) {}
func (stubBridge) ScreenCaptureTrusted() bool    { return false }
func (stubBridge) RequestScreenCapture()         {}
func (stubBridge) ScanScreenOCR(string, string) (string, error) {
	return "", errors.New("OCR unavailable")
}
func (stubBridge) Speak(string, string) bool { return false }
func (stubBridge) StopSpeaking()             {}
func (stubBridge) CreateCalendarEvent(context.Context, string, string, string, string) error {
	return errors.New("Calendar unavailable")
}
func (stubBridge) OpenPath(string, int) error { return errors.New("OpenPath unavailable") }
