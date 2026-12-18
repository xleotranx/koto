package platform

import (
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

func TestResolvePath(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	file := filepath.Join(home, "note.txt")
	if err := os.WriteFile(file, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	inputs := []string{file, "~/note.txt"}
	if runtime.GOOS == "windows" {
		inputs = append(inputs, `~\note.txt`)
	}
	for _, in := range inputs {
		if got, err := resolvePath(in); err != nil || got != file {
			t.Errorf("resolvePath(%q) = %q, %v, want %q", in, got, err, file)
		}
	}
	for _, in := range []string{filepath.Join(home, "missing.txt"), "-a/Applications/Calendar.app", "note.txt"} {
		if got, err := resolvePath(in); err == nil {
			t.Errorf("resolvePath(%q) = %q, want an error", in, got)
		}
	}
}
