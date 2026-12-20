//go:build windows

package platform

import (
	"context"
	"fmt"
	"os"
	"strings"
	"time"
	"unsafe"
)

func escapeICSValue(s string) string {
	s = strings.ReplaceAll(s, "\r\n", "\n")
	s = strings.ReplaceAll(s, "\r", "\n")
	s = strings.ReplaceAll(s, `\`, `\\`)
	s = strings.ReplaceAll(s, ";", `\;`)
	s = strings.ReplaceAll(s, ",", `\,`)
	s = strings.ReplaceAll(s, "\n", `\n`)
	return s
}

func buildICS(title string, start, end, now time.Time, notes string) string {
	var b strings.Builder
	b.WriteString("BEGIN:VCALENDAR\r\n")
	b.WriteString("VERSION:2.0\r\n")
	b.WriteString("PRODID:-//Koto//Proactive Calendar//EN\r\n")
	b.WriteString("BEGIN:VEVENT\r\n")
	fmt.Fprintf(&b, "UID:koto-%d@local\r\n", now.UnixNano())
	fmt.Fprintf(&b, "DTSTAMP:%s\r\n", now.UTC().Format("20060102T150405Z"))
	fmt.Fprintf(&b, "DTSTART:%s\r\n", start.UTC().Format("20060102T150405Z"))
	fmt.Fprintf(&b, "DTEND:%s\r\n", end.UTC().Format("20060102T150405Z"))
	fmt.Fprintf(&b, "SUMMARY:%s\r\n", escapeICSValue(strings.TrimSpace(title)))
	if strings.TrimSpace(notes) != "" {
		fmt.Fprintf(&b, "DESCRIPTION:%s\r\n", escapeICSValue(strings.TrimSpace(notes)))
	}
	b.WriteString("END:VEVENT\r\n")
	b.WriteString("END:VCALENDAR\r\n")
	return b.String()
}

func (b *windowsBridge) CreateCalendarEvent(ctx context.Context, title, startISO, endISO, notes string) (CalendarResult, error) {
	if err := ctx.Err(); err != nil {
		return CalendarPending, err
	}
	start, err := parseCalendarDateTime(startISO)
	if err != nil {
		return CalendarPending, err
	}
	end, err := parseCalendarDateTime(endISO)
	if err != nil {
		return CalendarPending, err
	}
	if strings.TrimSpace(title) == "" {
		return CalendarPending, fmt.Errorf("calendar: title is required")
	}

	now := time.Now()
	cleanupOldEventFiles(os.TempDir(), now, 24*time.Hour)
	ics := buildICS(title, start, end, now, notes)
	f, err := os.CreateTemp("", "koto-event-*.ics")
	if err != nil {
		return CalendarPending, fmt.Errorf("calendar: %w", err)
	}
	path := f.Name()
	if _, err := f.WriteString(ics); err != nil {
		_ = f.Close()
		_ = os.Remove(path)
		return CalendarPending, fmt.Errorf("calendar: %w", err)
	}
	if err := f.Close(); err != nil {
		_ = os.Remove(path)
		return CalendarPending, fmt.Errorf("calendar: %w", err)
	}

	if err := ctx.Err(); err != nil {
		_ = os.Remove(path)
		return CalendarPending, err
	}

	r, _, callErr := procShellExecuteW.Call(0, uintptr(unsafe.Pointer(u16Ptr("open"))), uintptr(unsafe.Pointer(u16Ptr(path))), 0, 0, swShowNormal)
	if r <= 32 {
		_ = os.Remove(path)
		return CalendarPending, fmt.Errorf("calendar: couldn't open event file (%v)", callErr)
	}
	time.AfterFunc(5*time.Minute, func() { _ = os.Remove(path) })
	return CalendarImportOpened, nil
}
