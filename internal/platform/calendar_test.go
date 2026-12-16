package platform

import (
	"strconv"
	"testing"
	"time"
)

func TestParseCalendarTime(t *testing.T) {
	got, err := parseCalendarTime("2026-12-17 15:30:05")
	if err != nil {
		t.Fatalf("parseCalendarTime: %v", err)
	}
	want := [6]string{"2026", "12", "17", "15", "30", "5"}
	if got != want {
		t.Fatalf("components = %v, want %v", got, want)
	}

	rfc, _ := time.Parse(time.RFC3339, "2026-12-17T15:30:00+07:00")
	local := rfc.In(time.Local)
	wantRFC := [6]string{
		strconv.Itoa(local.Year()), strconv.Itoa(int(local.Month())), strconv.Itoa(local.Day()),
		strconv.Itoa(local.Hour()), strconv.Itoa(local.Minute()), strconv.Itoa(local.Second()),
	}
	got, err = parseCalendarTime("2026-12-17T15:30:00+07:00")
	if err != nil || got != wantRFC {
		t.Fatalf("RFC3339 components = %v (err=%v), want %v", got, err, wantRFC)
	}

	for _, bad := range []string{"", "tomorrow 3pm", "2026-13-40 25:00:00"} {
		if _, err := parseCalendarTime(bad); err == nil {
			t.Fatalf("expected error for %q", bad)
		}
	}
}
