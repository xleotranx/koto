package platform

import (
	"runtime"
	"strings"
	"syscall"
	"time"
	"unsafe"
)

var setForeground = user32.NewProc("SetForegroundWindow")

func (s editorState) replaced(target automationTarget, original, next string) (string, bool) {
	if target.id == "" || s.automationTarget != target || s.selected != original || original == "" || strings.ContainsRune(next, 0) {
		return "", false
	}
	return s.text[:s.offset] + next + s.text[s.offset+len(original):], true
}

// TextPattern has no range setter. Paste once into the verified selection:
// ValuePattern.SetValue would overwrite the entire editor, and synthesizing
// Enter for multiline text could send a chat message.
func (b *windowsBridge) replaceEditor(token uint64, hwnd uintptr, target automationTarget, original, next string) bool {
	fg, _, _ := procGetForegroundWindow.Call()
	if fg != hwnd {
		var pid uint32
		procGetWindowThreadProcessId.Call(fg, uintptr(unsafe.Pointer(&pid)))
		if pid != ownPID() {
			return false
		}
		procGetWindowThreadProcessId.Call(hwnd, uintptr(unsafe.Pointer(&pid)))
		if pid != target.pid {
			return false
		}
		if ok, _, _ := setForeground.Call(hwnd); ok == 0 {
			return false
		}
	}
	state := readEditor(hwnd, false)
	expected, ok := state.replaced(target, original, next)
	if !ok {
		return false
	}
	if !clipboardCopying.CompareAndSwap(false, true) {
		return false
	}
	defer clipboardCopying.Store(false)
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	// A message-only window owns the temporary clipboard data.
	owner, _, _ := procCreateWindowExW.Call(0, uintptr(unsafe.Pointer(u16Ptr("STATIC"))), 0, 0, 0, 0, 0, 0, ^uintptr(2), 0, 0, 0)
	if owner == 0 {
		return false
	}
	defer procDestroyWindow.Call(owner)
	saved, ok := stagePaste(owner, next)
	if !ok {
		return false
	}
	// Windows synthesizes additional formats on CloseClipboard.
	seq := clipSeqNum()
	if current, _, _ := user32.NewProc("GetClipboardOwner").Call(); current != owner {
		return false
	}
	defer func() {
		if openOwnedClipboard(owner) {
			defer procCloseClipboard.Call()
			if clipSeqNum() == seq {
				restoreOpenClipboard(saved)
			}
		}
	}()
	// Clipboard acquisition may have waited for another process. Revalidate
	// the selection and token immediately before dispatch.
	if _, valid := readEditor(hwnd, false).replaced(target, original, next); !valid {
		return false
	}
	b.focusMu.Lock()
	valid := b.targetID == token && b.targetHwnd == hwnd && b.automation == target
	if valid && clipSeqNum() == seq && sendPaste(hwnd) {
		b.targetID++
		b.automation = automationTarget{}
		b.targetHwnd = 0
		b.original = ""
	} else {
		valid = false
	}
	b.focusMu.Unlock()
	if !valid {
		return false
	}
	for _, delay := range []time.Duration{20, 40, 80, 160} {
		sleepHighRes(delay * time.Millisecond)
		after := readEditor(hwnd, true)
		if after.id == target.id && after.pid == target.pid && editorTextMatches(after.text, expected) {
			return true
		}
	}
	return false
}

// Chromium may protect a space at a rich-text boundary with NBSP after
// paste. Accept this only for readback, never when authorizing a selection.
func editorTextMatches(actual, expected string) bool {
	normalize := func(text string) string { return strings.ReplaceAll(normalizeLines(text), "\u00a0", " ") }
	return normalize(actual) == normalize(expected)
}

func normalizeLines(text string) string {
	return strings.ReplaceAll(strings.ReplaceAll(text, "\r\n", "\n"), "\r", "\n")
}

func stagePaste(owner uintptr, text string) ([]savedClipFormat, bool) {
	units, err := syscall.UTF16FromString(strings.ReplaceAll(normalizeLines(text), "\n", "\r\n"))
	if err != nil || len(units) > maxWin32TextUnits {
		return nil, false
	}
	h, _, _ := procGlobalAlloc.Call(gmemMoveable, uintptr(len(units)*2))
	if h == 0 {
		return nil, false
	}
	defer func() {
		if h != 0 {
			procGlobalFree.Call(h)
		}
	}()
	ptr, _, _ := procGlobalLock.Call(h)
	if ptr == 0 {
		return nil, false
	}
	copy(unsafe.Slice((*uint16)(nativePtr(ptr)), len(units)), units)
	procGlobalUnlock.Call(h)
	if !openOwnedClipboard(owner) {
		return nil, false
	}
	defer procCloseClipboard.Call()
	saved, ok := backupClipboard()
	if !ok {
		return nil, false
	}
	if r, _, _ := procEmptyClipboard.Call(); r == 0 {
		return nil, false
	}
	if r, _, _ := procSetClipboardData.Call(cfUnicodeText, h); r == 0 {
		restoreOpenClipboard(saved)
		return nil, false
	}
	h = 0 // ownership passed to Windows
	return saved, true
}

func sendPaste(hwnd uintptr) bool {
	for _, key := range []uint16{vkControl, vkShift, vkMenu, 0x5b, 0x5c, 'V'} {
		if keyDown(key) {
			return false
		}
	}
	if fg, _, _ := procGetForegroundWindow.Call(); fg != hwnd {
		return false
	}
	events := [...]inputEvent{
		{typ: inputKeyboard, ki: keybdInput{wVk: vkControl}},
		{typ: inputKeyboard, ki: keybdInput{wVk: 'V'}},
		{typ: inputKeyboard, ki: keybdInput{wVk: 'V', dwFlags: keyEventFKeyUp}},
		{typ: inputKeyboard, ki: keybdInput{wVk: vkControl, dwFlags: keyEventFKeyUp}},
	}
	n, _, _ := procSendInput.Call(uintptr(len(events)), uintptr(unsafe.Pointer(&events[0])), unsafe.Sizeof(events[0]))
	return n == uintptr(len(events))
}
