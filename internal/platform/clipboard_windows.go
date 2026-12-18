//go:build windows

package platform

import (
	"strings"
	"sync/atomic"
	"time"
	"unicode/utf16"
	"unsafe"
)

const (
	maxSingleClipBytes = 2 << 20 // 2 MiB
	maxTotalClipBytes  = 4 << 20 // 4 MiB
	cfUnicodeText      = 13
	gmemMoveable       = 0x0002

	inputKeyboard   = 1
	keyEventFKeyUp  = 0x0002
	vkShift         = 0x10
	vkControl       = 0x11
	vkMenu          = 0x12
	vkC             = 0x43
	vkX             = 0x58
)

var clipboardCopying atomic.Bool

type savedClipFormat struct {
	format uint32
	data   []byte
}

type keybdInput struct {
	wVk         uint16
	wScan       uint16
	dwFlags     uint32
	time        uint32
	dwExtraInfo uintptr
	_           [8]byte
}

type inputEvent struct {
	typ uint32
	ki  keybdInput
}

func openClipboardWithRetry() bool {
	for range 5 {
		if r, _, _ := procOpenClipboard.Call(0); r != 0 {
			return true
		}
		time.Sleep(2 * time.Millisecond)
	}
	return false
}

// isHGlobalClipFormat reports whether format carries an HGLOBAL memory handle
// that can be safely duplicated with GlobalSize/GlobalLock. GDI handles and
// owner-display formats (CF_BITMAP, CF_PALETTE, CF_ENHMETAFILE, etc.) are not
// HGLOBALs and must not be passed to GlobalLock.
func isHGlobalClipFormat(format uint32) bool {
	switch format {
	case 1, // CF_TEXT
		7,  // CF_OEMTEXT
		8,  // CF_DIB
		11, // CF_RIFF
		12, // CF_WAVE
		13, // CF_UNICODETEXT
		15, // CF_HDROP
		16, // CF_LOCALE
		17: // CF_DIBV5
		return true
	}
	return format >= 0xC000
}

// isSynthesizedTextOrGDI reports formats Windows auto-synthesizes from
// CF_UNICODETEXT or CF_DIB.
func isSynthesizedTextOrGDI(format uint32) bool {
	switch format {
	case 2, // CF_BITMAP
		9,  // CF_PALETTE
		14: // CF_ENHMETAFILE
		return true
	}
	return false
}

func backupClipboard() ([]savedClipFormat, bool) {
	count, _, _ := procCountClipboardFormats.Call()
	if count == 0 {
		return nil, true
	}
	var saved []savedClipFormat
	total := 0
	var fmtID uintptr
	hasUnicode := false
	for {
		fmtID, _, _ = procEnumClipboardFormats.Call(fmtID)
		if fmtID == 0 {
			break
		}
		f := uint32(fmtID)
		if f == cfUnicodeText {
			hasUnicode = true
		}
		if !isHGlobalClipFormat(f) {
			if isSynthesizedTextOrGDI(f) {
				continue
			}
			return nil, false
		}
		hMem, _, _ := procGetClipboardData.Call(fmtID)
		if hMem == 0 {
			return nil, false
		}
		sz, _, _ := procGlobalSize.Call(hMem)
		if sz == 0 {
			continue
		}
		if int(sz) > maxSingleClipBytes || total+int(sz) > maxTotalClipBytes {
			return nil, false
		}
		ptr, _, _ := procGlobalLock.Call(hMem)
		if ptr == 0 {
			return nil, false
		}
		cp := make([]byte, int(sz))
		copy(cp, unsafe.Slice((*byte)(nativePtr(ptr)), int(sz)))
		procGlobalUnlock.Call(hMem)
		total += len(cp)
		saved = append(saved, savedClipFormat{format: f, data: cp})
	}
	if hasUnicode {
		// Windows synthesizes CF_TEXT/CF_OEMTEXT automatically from CF_UNICODETEXT.
		filtered := saved[:0]
		for _, item := range saved {
			if item.format == 1 || item.format == 7 {
				continue
			}
			filtered = append(filtered, item)
		}
		saved = filtered
	}
	if len(saved) == 0 && count > 0 {
		return nil, false
	}
	return saved, true
}

func restoreClipboard(saved []savedClipFormat) {
	if !openClipboardWithRetry() {
		return
	}
	defer procCloseClipboard.Call()
	procEmptyClipboard.Call()
	for _, item := range saved {
		if len(item.data) == 0 {
			continue
		}
		hMem, _, _ := procGlobalAlloc.Call(gmemMoveable, uintptr(len(item.data)))
		if hMem == 0 {
			continue
		}
		ptr, _, _ := procGlobalLock.Call(hMem)
		if ptr == 0 {
			procGlobalFree.Call(hMem)
			continue
		}
		copy(unsafe.Slice((*byte)(nativePtr(ptr)), len(item.data)), item.data)
		procGlobalUnlock.Call(hMem)
		if r, _, _ := procSetClipboardData.Call(uintptr(item.format), hMem); r == 0 {
			procGlobalFree.Call(hMem)
		}
	}
}

func readClipboardUnicodeText() string {
	hMem, _, _ := procGetClipboardData.Call(cfUnicodeText)
	if hMem == 0 {
		return ""
	}
	sz, _, _ := procGlobalSize.Call(hMem)
	if sz < 2 {
		return ""
	}
	ptr, _, _ := procGlobalLock.Call(hMem)
	if ptr == 0 {
		return ""
	}
	defer procGlobalUnlock.Call(hMem)
	raw := unsafe.Slice((*uint16)(nativePtr(ptr)), int(sz/2))
	if idx := bytesIndexZero16(raw); idx >= 0 {
		raw = raw[:idx]
	}
	return string(utf16.Decode(raw))
}

func bytesIndexZero16(s []uint16) int {
	for i, v := range s {
		if v == 0 {
			return i
		}
	}
	return -1
}

func clipSeqNum() uint32 {
	r, _, _ := procGetClipboardSequenceNumber.Call()
	return uint32(r)
}

func keyDown(vk uint16) bool {
	st, _, _ := procGetAsyncKeyState.Call(uintptr(vk))
	return int16(st) < 0
}

func userIsCopying() bool {
	return keyDown(vkControl) && (keyDown(vkC) || keyDown(vkX))
}

func sendCtrlC() {
	var events []inputEvent
	if keyDown(vkShift) {
		events = append(events, inputEvent{typ: inputKeyboard, ki: keybdInput{wVk: vkShift, dwFlags: keyEventFKeyUp}})
	}
	if keyDown(vkMenu) {
		events = append(events, inputEvent{typ: inputKeyboard, ki: keybdInput{wVk: vkMenu, dwFlags: keyEventFKeyUp}})
	}
	events = append(events,
		inputEvent{typ: inputKeyboard, ki: keybdInput{wVk: vkControl}},
		inputEvent{typ: inputKeyboard, ki: keybdInput{wVk: vkC}},
		inputEvent{typ: inputKeyboard, ki: keybdInput{wVk: vkC, dwFlags: keyEventFKeyUp}},
		inputEvent{typ: inputKeyboard, ki: keybdInput{wVk: vkControl, dwFlags: keyEventFKeyUp}},
	)
	procSendInput.Call(uintptr(len(events)), uintptr(unsafe.Pointer(&events[0])), unsafe.Sizeof(events[0]))
}

func copyViaClipboard() string {
	if !clipboardCopying.CompareAndSwap(false, true) {
		return ""
	}
	if !openClipboardWithRetry() {
		clipboardCopying.Store(false)
		return ""
	}
	before := clipSeqNum()
	saved, ok := backupClipboard()
	afterBackup := clipSeqNum()
	procCloseClipboard.Call()
	if !ok || afterBackup != before {
		clipboardCopying.Store(false)
		return ""
	}

	sendCtrlC()

	polls := [...]time.Duration{
		1 * time.Millisecond, 1 * time.Millisecond, 2 * time.Millisecond,
		3 * time.Millisecond, 4 * time.Millisecond, 5 * time.Millisecond,
		8 * time.Millisecond, 10 * time.Millisecond, 12 * time.Millisecond,
		14 * time.Millisecond,
	}
	for _, wait := range polls {
		time.Sleep(wait)
		if clipSeqNum() != before {
			var text string
			if openClipboardWithRetry() {
				text = readClipboardUnicodeText()
				procCloseClipboard.Call()
			}
			restoreClipboard(saved)
			clipboardCopying.Store(false)
			return strings.TrimSpace(text)
		}
	}

	// A slow app may still answer late; restore the user's clipboard unless
	// the user themselves pressed Ctrl+C or Ctrl+X.
	go func(saved []savedClipFormat, before uint32) {
		defer clipboardCopying.Store(false)
		for range 100 {
			time.Sleep(10 * time.Millisecond)
			if clipSeqNum() == before {
				continue
			}
			if !userIsCopying() {
				restoreClipboard(saved)
			}
			break
		}
	}(saved, before)
	return ""
}
