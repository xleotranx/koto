//go:build darwin && cgo

package platform

import (
	"os/exec"
	"path/filepath"
	"testing"
)

func TestClipboardCapture(t *testing.T) { runNativeTest(t, "clipboard_test.m") }

func TestReplaceAndUndo(t *testing.T) { runNativeTest(t, "replace_test.m") }

// runNativeTest builds and runs an Objective-C test program from testdata. It
// exits with an error after printing what failed.
func runNativeTest(t *testing.T, source string) {
	t.Helper()
	clang, err := exec.LookPath("clang")
	if err != nil {
		t.Skip("clang not found")
	}
	bin := filepath.Join(t.TempDir(), "native_test")
	build := exec.Command(clang, "-fobjc-arc", "-Wall", "-Werror", "-framework", "Cocoa", "-framework", "Carbon",
		"-o", bin, filepath.Join("testdata", source))
	if out, err := build.CombinedOutput(); err != nil {
		t.Fatalf("build: %v\n%s", err, out)
	}
	if out, err := exec.Command(bin).CombinedOutput(); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
}
