package platform

import (
	"fmt"
	"strings"
	"time"
)

// parseCalendarTime parses a model-provided timestamp and returns its local
// [year, month, day, hour, minute, second] components. AppleScript dates are
// built from these numbers because its string date parser follows the system
// locale, not ISO rules.
func parseCalendarTime(raw string) ([6]string, error) {
	s := strings.TrimSpace(raw)
	for _, layout := range []string{"2006-01-02 15:04:05", "2006-01-02 15:04", time.RFC3339} {
		t, err := time.ParseInLocation(layout, s, time.Local)
		if err != nil {
			continue
		}
		t = t.In(time.Local)
		return [6]string{
			fmt.Sprint(t.Year()), fmt.Sprint(int(t.Month())), fmt.Sprint(t.Day()),
			fmt.Sprint(t.Hour()), fmt.Sprint(t.Minute()), fmt.Sprint(t.Second()),
		}, nil
	}
	return [6]string{}, fmt.Errorf("calendar: invalid date %q", raw)
}
