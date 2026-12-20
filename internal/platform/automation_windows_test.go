package platform

import (
	"crypto/sha256"
	"fmt"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
	"unsafe"
)

func TestRichTextPasteReadback(t *testing.T) {
	if !editorTextMatches("Hi there,\r\nplease revise my\u00a0draft", "Hi there,\nplease revise my draft") {
		t.Fatal("browser space normalization should not report a failed paste")
	}
	if editorTextMatches("please revise my draft", "please revise my other draft") {
		t.Fatal("changed surrounding text must fail verification")
	}
}

func TestEditorSnapshot(t *testing.T) {
	text := "😀 hi hi!"
	target := automationTarget{pid: 12, id: "editor", offset: len("😀 hi "), document: sha256.Sum256([]byte(text))}
	state := editorState{automationTarget: target, selected: "hi", text: text}
	if result, ok := state.replaced(target, "hi", "你好"); !ok || result != "😀 hi 你好!" {
		t.Fatalf("replacement %q %v", result, ok)
	}
	for _, change := range []func(*editorState){
		func(s *editorState) { s.pid++ },
		func(s *editorState) { s.id = "other" },
		func(s *editorState) { s.offset = len("😀 ") },
		func(s *editorState) { s.selected = "other" },
		func(s *editorState) { s.document[0]++ },
	} {
		stale := state
		change(&stale)
		if _, ok := stale.replaced(target, "hi", "new"); ok {
			t.Fatal("accepted stale editor")
		}
	}
}

// Opt-in integration test. Runs a temporary, visible browser on an
// interactive Windows desktop. Do not use the keyboard during the test.
func TestEdgeSelection(t *testing.T) {
	edge := os.Getenv("KOTO_TEST_EDGE")
	if edge == "" {
		t.Skip("set KOTO_TEST_EDGE to the Edge executable")
	}
	for _, kind := range []string{"textarea", "contenteditable", "readonly", "password"} {
		t.Run(kind, func(t *testing.T) {
			dir := t.TempDir()
			title := fmt.Sprintf("KotoSelection%d", time.Now().UnixNano())
			page := filepath.Join(dir, "test.html")
			html := `<!doctype html><meta charset=utf-8><title>` + title + `</title>
 <textarea>before hello after</textarea>
 <div contenteditable=true role="textbox">before hello after</div>
 <input readonly value="before hello after">
 <input type=password value="before hello after">
 <script>
 const field=document.querySelector("` + map[string]string{"textarea": "textarea", "contenteditable": "div", "readonly": "[readonly]", "password": "[type=password]"}[kind] + `");
 field.focus();
 if(field.setSelectionRange)field.setSelectionRange(7,12);
 else getSelection().setBaseAndExtent(field.firstChild,7,field.firstChild,12);
 field.addEventListener('input',()=>{document.title=(field.value||field.innerText)==='before café\n世界 after'?'Success':'Unexpected input'});
 </script>`
			if err := os.WriteFile(page, []byte(html), 0600); err != nil {
				t.Fatal(err)
			}
			uri := url.URL{Scheme: "file", Path: "/" + filepath.ToSlash(page)}
			cmd := exec.Command(edge, "--no-first-run", "--disable-background-mode", "--user-data-dir="+filepath.Join(dir, "profile"), "--app="+uri.String())
			if err := cmd.Start(); err != nil {
				t.Fatal(err)
			}
			defer func() { _ = cmd.Process.Kill(); _ = cmd.Wait() }()
			var hwnd uintptr
			deadline := time.Now().Add(12 * time.Second)
			for time.Now().Before(deadline) {
				time.Sleep(150 * time.Millisecond)
				fg, _, _ := procGetForegroundWindow.Call()
				if strings.HasPrefix(windowTitleText(fg), title) {
					hwnd = fg
					break
				}
			}
			if hwnd == 0 {
				t.Fatal("test page did not receive focus")
			}
			defer func() { user32.NewProc("PostMessageW").Call(hwnd, 0x10, 0, 0); time.Sleep(900 * time.Millisecond) }()
			if kind == "readonly" || kind == "password" {
				time.Sleep(300 * time.Millisecond)
				s := readEditor(hwnd, false)
				if s.id != "" || s.password != (kind == "password") {
					t.Fatal("unexpected protected field classification")
				}
				return
			}
			b := &windowsBridge{}
			sel := b.CaptureSelection(true)
			if !sel.Writable || sel.Text != "hello" {
				t.Fatal("selection not writable")
			}
			before := clipboardDigest(t)
			runtime.LockOSThread()
			defer runtime.UnlockOSThread()
			popup, _, _ := procCreateWindowExW.Call(0, uintptr(unsafe.Pointer(u16Ptr("STATIC"))), uintptr(unsafe.Pointer(u16Ptr("Koto test popup"))), 0x90c00000, 10, 10, 240, 80, 0, 0, 0, 0)
			if popup == 0 {
				t.Fatal("could not create test popup")
			}
			defer procDestroyWindow.Call(popup)
			setForeground.Call(popup)
			if fg, _, _ := procGetForegroundWindow.Call(); fg != popup {
				t.Fatal("test popup did not receive focus")
			}
			if !b.ReplaceText(sel.TargetID, "hello", "café\n世界", false) {
				t.Fatalf("replace failed, test title %q", windowTitleText(hwnd))
			}
			if clipboardDigest(t) != before {
				t.Fatal("clipboard text was not restored")
			}
			for range 15 {
				if strings.HasPrefix(windowTitleText(hwnd), "Success") {
					break
				}
				time.Sleep(20 * time.Millisecond)
			}
			if !strings.HasPrefix(windowTitleText(hwnd), "Success") {
				t.Fatal("unexpected editor content")
			}
		})
	}
}

func clipboardDigest(t *testing.T) [32]byte {
	t.Helper()
	if !openClipboardWithRetry() {
		t.Fatal("clipboard unavailable")
	}
	defer procCloseClipboard.Call()
	return sha256.Sum256([]byte(readClipboardUnicodeText()))
}
