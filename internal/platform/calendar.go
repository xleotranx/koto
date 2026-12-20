package platform

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// parseCalendarDateTime parses a model-provided timestamp in local time.
func parseCalendarDateTime(raw string) (time.Time, error) {
	s := strings.TrimSpace(raw)
	for _, layout := range []string{"2006-01-02 15:04:05", "2006-01-02 15:04", time.RFC3339} {
		t, err := time.ParseInLocation(layout, s, time.Local)
		if err != nil {
			continue
		}
		return t.In(time.Local), nil
	}
	return time.Time{}, fmt.Errorf("calendar: invalid date %q", raw)
}

// cleanupOldEventFiles removes leftover calendar files older than maxAge.
func cleanupOldEventFiles(dir string, now time.Time, maxAge time.Duration) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return
	}
	for _, entry := range entries {
		name := entry.Name()
		if !strings.HasPrefix(name, "koto-event-") || !strings.HasSuffix(name, ".ics") {
			continue
		}
		info, err := entry.Info()
		if err != nil {
			continue
		}
		if now.Sub(info.ModTime()) > maxAge {
			_ = os.Remove(filepath.Join(dir, name))
		}
	}
}

// parseCalendarTime parses a model-provided timestamp and returns its local
// [year, month, day, hour, minute, second] components. AppleScript dates are
// built from these numbers because its string date parser follows the system
// locale, not ISO rules.
func parseCalendarTime(raw string) ([6]string, error) {
	t, err := parseCalendarDateTime(raw)
	if err != nil {
		return [6]string{}, err
	}
	return [6]string{
		fmt.Sprint(t.Year()), fmt.Sprint(int(t.Month())), fmt.Sprint(t.Day()),
		fmt.Sprint(t.Hour()), fmt.Sprint(t.Minute()), fmt.Sprint(t.Second()),
	}, nil
}
