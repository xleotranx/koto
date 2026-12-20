package platform

import (
	"os"
	"path/filepath"
	"strconv"
	"testing"
	"time"
)

func TestCleanupOldEventFiles(t *testing.T) {
	dir := t.TempDir()
	now := time.Now()
	oldPath := filepath.Join(dir, "koto-event-old.ics")
	freshPath := filepath.Join(dir, "koto-event-new.ics")
	otherPath := filepath.Join(dir, "other.ics")
	for _, p := range []string{oldPath, freshPath, otherPath} {
		if err := os.WriteFile(p, []byte("event"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	old := now.Add(-25 * time.Hour)
	if err := os.Chtimes(oldPath, old, old); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(otherPath, old, old); err != nil {
		t.Fatal(err)
	}
	cleanupOldEventFiles(dir, now, 24*time.Hour)
	if _, err := os.Stat(oldPath); !os.IsNotExist(err) {
		t.Fatal("old event file was not removed")
	}
	for _, p := range []string{freshPath, otherPath} {
		if _, err := os.Stat(p); err != nil {
			t.Fatalf("%s was removed: %v", p, err)
		}
	}
}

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
