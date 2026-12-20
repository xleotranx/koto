//go:build windows

package platform

import (
	"bytes"
	"encoding/binary"
	"strings"
	"testing"
	"time"
)

func TestWindowsSensitiveAndIgnoredApps(t *testing.T) {
	for _, sensitive := range []string{"1Password.exe", "bitwarden.exe", "KeePassXC.exe", "credentialuibroker.exe"} {
		if !isSensitiveApp(sensitive) {
			t.Errorf("expected %q to be sensitive", sensitive)
		}
	}
	if isSensitiveApp("notepad.exe") {
		t.Error("notepad.exe should not be sensitive")
	}

	b := &windowsBridge{}
	b.SetIgnoredBundles([]string{"  Code.exe ", "", "NOTEPAD.EXE"})
	if !b.isIgnoredApp("code.exe") || !b.isIgnoredApp("notepad.exe") || b.isIgnoredApp("chrome.exe") {
		t.Fatalf("unexpected ignored check results")
	}
}

func TestFriendlyAppName(t *testing.T) {
	id, name := friendlyAppName(`C:\Windows\System32\notepad.exe`, "Untitled - Notepad")
	if id != "notepad.exe" || name != "Notepad" {
		t.Fatalf("got (%q, %q), want (notepad.exe, Notepad)", id, name)
	}
	id, name = friendlyAppName(`C:\Apps\acme-notes.exe`, "")
	if id != "acme-notes.exe" || name != "Acme-notes" {
		t.Fatalf("got (%q, %q), want (acme-notes.exe, Acme-notes)", id, name)
	}
}

func TestUTF16TrimAndReplaceInner(t *testing.T) {
	orig := "  😀 hello  "
	trimmed, start, end, ok := computeTrimBounds(orig)
	if !ok || trimmed != "😀 hello" || start != 2 || end != 10 {
		t.Fatalf("computeTrimBounds = (%q, %d, %d, %v)", trimmed, start, end, ok)
	}
	got, ok := replaceUTF16Inner(orig, start, end, "world")
	if !ok || got != "  world  " {
		t.Fatalf("replaceUTF16Inner = (%q, %v)", got, ok)
	}
}

func TestBuildICS(t *testing.T) {
	start := time.Date(2026, 12, 18, 15, 0, 0, 0, time.UTC)
	end := start.Add(time.Hour)
	now := time.Date(2026, 12, 18, 12, 0, 0, 0, time.UTC)
	ics := buildICS("Design, Sync; Q4", start, end, now, "Line 1\nLine 2 \\ check")
	for _, want := range []string{
		"BEGIN:VCALENDAR\r\n",
		"DTSTART:20261218T150000Z\r\n",
		"DTEND:20261218T160000Z\r\n",
		`SUMMARY:Design\, Sync\; Q4` + "\r\n",
		`DESCRIPTION:Line 1\nLine 2 \\ check` + "\r\n",
		"END:VCALENDAR\r\n",
	} {
		if !strings.Contains(ics, want) {
			t.Errorf("ICS missing %q in:\n%s", want, ics)
		}
	}
}

func TestLateClipboardRestoreOnlyForTargetApp(t *testing.T) {
	if shouldRestoreLateClipboard(10, 20, false) {
		t.Fatal("restored over another app's copy")
	}
	if shouldRestoreLateClipboard(10, 10, true) {
		t.Fatal("restored while the user was copying")
	}
	if !shouldRestoreLateClipboard(10, 10, false) {
		t.Fatal("did not restore the target app's late copy")
	}
}

func TestClipboardFormatHelpers(t *testing.T) {
	if !isHGlobalClipFormat(cfUnicodeText) || !isHGlobalClipFormat(0xC001) {
		t.Error("expected UnicodeText and registered formats to be HGLOBAL")
	}
	if isHGlobalClipFormat(2) {
		t.Error("CF_BITMAP is not an HGLOBAL format")
	}
}

func TestDimBGRABufferAndWriteCroppedBMP(t *testing.T) {
	src := make([]byte, 4*4*4)
	for i := 0; i < len(src); i += 4 {
		src[i+0] = 100
		src[i+1] = 200
		src[i+2] = 50
		src[i+3] = 0
	}
	dst := make([]byte, len(src))
	dimBGRABuffer(dst, src)
	if dst[0] != 57 || dst[1] != 115 || dst[2] != 28 || dst[3] != 255 {
		t.Fatalf("dimBGRABuffer pixel = [%d %d %d %d], want [57 115 28 255]", dst[0], dst[1], dst[2], dst[3])
	}

	var buf bytes.Buffer
	if err := writeCroppedBMP(&buf, src, 4, w32Rect{Left: 1, Top: 1, Right: 3, Bottom: 3}); err != nil {
		t.Fatalf("writeCroppedBMP: %v", err)
	}
	raw := buf.Bytes()
	if len(raw) != 54+2*2*4 {
		t.Fatalf("BMP len = %d, want %d", len(raw), 54+16)
	}
	if raw[0] != 'B' || raw[1] != 'M' {
		t.Fatalf("invalid BMP signature: %q", raw[:2])
	}
	if w := int32(binary.LittleEndian.Uint32(raw[18:22])); w != 2 {
		t.Fatalf("BMP width = %d, want 2", w)
	}
	if h := int32(binary.LittleEndian.Uint32(raw[22:26])); h != -2 {
		t.Fatalf("BMP height = %d, want -2 (top-down)", h)
	}
	if raw[54] != 100 || raw[55] != 200 || raw[56] != 50 {
		t.Fatalf("BMP pixel = %v, want [100 200 50]", raw[54:57])
	}
}

func TestSAPIVoiceCOMInitAndStop(t *testing.T) {
	if !initSAPIVoice() {
		t.Fatal("initSAPIVoice failed: expected Windows COM SAPI.SpVoice to initialize")
	}
	b := &windowsBridge{}
	b.StopSpeaking()
}

func BenchmarkDimBGRABuffer4K(b *testing.B) {
	const size = 3840 * 2160 * 4
	src := make([]byte, size)
	dst := make([]byte, size)
	for i := range src {
		src[i] = byte(i)
	}
	b.SetBytes(size)
	for b.Loop() {
		dimBGRABuffer(dst, src)
	}
}

func TestWinDIPSpaceMixedDPI(t *testing.T) {
	// Primary 1920x1080 @ 150% (144 DPI), secondary to the right 2560x1440 @ 100% (96 DPI).
	s := newWinDIPSpace([]winDisplay{
		{bounds: w32Rect{0, 0, 1920, 1080}, dpi: 144},
		{bounds: w32Rect{1920, 0, 4480, 1440}, dpi: 96},
	}, 96)
	if pt := s.pointToDIP(144, 144); pt != (Point{96, 96}) {
		t.Errorf("primary DIP = %+v, want {96, 96}", pt)
	}
	if pt := s.pointToDIP(1920+100, 50); pt != (Point{1920 + 100, 50}) {
		t.Errorf("secondary DIP = %+v, want {2020, 50}", pt)
	}
}
