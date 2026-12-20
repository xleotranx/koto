package platform

import (
	"crypto/sha256"
	"runtime"
	"strings"
	"syscall"
	"time"
	"unicode/utf16"
	"unsafe"
)

// UIAutomationClient.h. Keep COM interfaces on the worker's MTA thread.
// Only a value snapshot crosses the gap between capture and Replace.
var (
	clsidAutomation = comGUID{0xff48dba4, 0x60ef, 0x4201, [8]byte{0xaa, 0x87, 0x54, 0x10, 0x3e, 0xef, 0x59, 0x4e}}
	iidAutomation   = comGUID{0x30cbe57d, 0xd9d0, 0x452a, [8]byte{0xab, 0x13, 0x7a, 0xc5, 0xac, 0x48, 0x25, 0xee}}
	automationTypes = systemDLL("oleaut32.dll")
	arrayDestroy    = automationTypes.NewProc("SafeArrayDestroy")
	arrayBound      = automationTypes.NewProc("SafeArrayGetUBound")
	arrayAccess     = automationTypes.NewProc("SafeArrayAccessData")
	arrayUnlock     = automationTypes.NewProc("SafeArrayUnaccessData")
	freeString      = automationTypes.NewProc("SysFreeString")
	stringLength    = automationTypes.NewProc("SysStringLen")
	clearVariant    = automationTypes.NewProc("VariantClear")
)

const (
	uiaFocusedElement  = 8
	elementRuntimeID   = 4
	elementPattern     = 16
	elementPID         = 20
	elementControlType = 21
	elementFocused     = 26
	elementEnabled     = 28
	elementPassword    = 35
	textSelection      = 5
	textDocument       = 7
	rangeAttribute     = 9
	rangeText          = 12
	rangeMoveEndpoint  = 15
	valueReadOnly      = 5
	patternValue       = 10002
	patternText        = 10014
	attributeReadOnly  = 40015
	controlEdit        = 50004
	controlDocument    = 50030
	controlPane        = 50033
)

type automationTarget struct {
	pid      uint32
	id       string
	offset   int
	document [32]byte
}

type editorState struct {
	automationTarget
	text, selected string
	password       bool
}

type automationObject struct{ vtable *[64]uintptr }

//go:uintptrescapes
func (o *automationObject) call(slot int, args ...uintptr) bool {
	hr, _, _ := syscall.SyscallN(o.vtable[slot], append([]uintptr{uintptr(unsafe.Pointer(o))}, args...)...)
	return int32(hr) == 0
}

func (o *automationObject) release() { o.call(2) }

func (o *automationObject) child(slot int, args ...uintptr) *automationObject {
	var obj *automationObject
	var ok bool
	if len(args) == 0 {
		ok = o.call(slot, uintptr(unsafe.Pointer(&obj)))
	} else {
		ok = o.call(slot, args[0], uintptr(unsafe.Pointer(&obj)))
	}
	if !ok {
		return nil
	}
	return obj
}

func (o *automationObject) number(slot int) int32 {
	var n int32
	if !o.call(slot, uintptr(unsafe.Pointer(&n))) {
		return -1
	}
	return n
}

// UIA runtime IDs are zero-based SAFEARRAYs of 32-bit integers.
func (o *automationObject) runtimeID() string {
	var a uintptr
	if !o.call(elementRuntimeID, uintptr(unsafe.Pointer(&a))) || a == 0 {
		return ""
	}
	defer arrayDestroy.Call(a)
	var last int32
	if hr, _, _ := arrayBound.Call(a, 1, uintptr(unsafe.Pointer(&last))); hr != 0 || last < 0 || last > 255 {
		return ""
	}
	var data *byte
	if hr, _, _ := arrayAccess.Call(a, uintptr(unsafe.Pointer(&data))); hr != 0 {
		return ""
	}
	defer arrayUnlock.Call(a)
	return string(unsafe.Slice(data, 4*(last+1)))
}

func (o *automationObject) text() (string, bool) {
	var b uintptr
	if !o.call(rangeText, maxWin32TextUnits+1, uintptr(unsafe.Pointer(&b))) {
		return "", false
	}
	if b == 0 {
		return "", true
	}
	defer freeString.Call(b)
	n, _, _ := stringLength.Call(b)
	if n > maxWin32TextUnits {
		return "", false
	}
	return string(utf16.Decode(unsafe.Slice((*uint16)(nativePtr(b)), n))), true
}

func editableRange(element, selection *automationObject, kind int32) bool {
	// A document may contain both read-only and editable regions. Never
	// infer writability just because the provider implements TextPattern.
	var attr struct {
		Kind     uint16
		Reserved [3]uint16
		Value    int16
		Padding  [14]byte
	}
	known := selection.call(rangeAttribute, attributeReadOnly, uintptr(unsafe.Pointer(&attr))) && attr.Kind == 11 // VT_BOOL
	defer clearVariant.Call(uintptr(unsafe.Pointer(&attr)))
	if known && attr.Value != 0 {
		return false
	}
	if value := element.child(elementPattern, patternValue); value != nil {
		defer value.release()
		return value.number(valueReadOnly) == 0 && (kind == controlEdit || known)
	}
	return known
}

func readEditor(hwnd uintptr, verify bool) (s editorState) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	if hr, _, _ := procCoInitializeEx.Call(0, 0); int32(hr) < 0 {
		return
	}
	defer procCoUninitialize.Call()
	var client *automationObject
	if hr, _, _ := procCoCreateInstance.Call(uintptr(unsafe.Pointer(&clsidAutomation)), 0, 1, uintptr(unsafe.Pointer(&iidAutomation)), uintptr(unsafe.Pointer(&client))); hr != 0 || client == nil {
		return
	}
	defer client.release()
	// Chromium can initially expose its outer pane while initializing the
	// accessibility tree. Wait briefly for the actual focused editor.
	element := client.child(uiaFocusedElement)
	for _, delay := range []time.Duration{30, 60, 90} {
		if element == nil || element.number(elementControlType) != controlPane || element.number(elementFocused) != 0 {
			break
		}
		element.release()
		sleepHighRes(delay * time.Millisecond)
		element = client.child(uiaFocusedElement)
	}
	if element == nil {
		return
	}
	defer element.release()
	if element.number(elementPassword) != 0 {
		s.password = true
		return
	}
	kind := element.number(elementControlType)
	if (kind != controlEdit && kind != controlDocument) || element.number(elementEnabled) != 1 || element.number(elementFocused) != 1 {
		return
	}
	var pid uint32
	procGetWindowThreadProcessId.Call(hwnd, uintptr(unsafe.Pointer(&pid)))
	if pid == 0 || int32(pid) != element.number(elementPID) {
		return
	}
	pattern := element.child(elementPattern, patternText)
	if pattern == nil {
		return
	}
	defer pattern.release()
	var selected *automationObject
	if !verify {
		ranges := pattern.child(textSelection)
		if ranges == nil {
			return
		}
		defer ranges.release()
		if ranges.number(3) != 1 {
			return
		}
		selected = ranges.child(4, 0)
		if selected == nil {
			return
		}
		defer selected.release()
		text, ok := selected.text()
		if !ok || strings.TrimSpace(text) == "" || !editableRange(element, selected, kind) {
			return
		}
		s.selected = text
	}
	id := element.runtimeID()
	if id == "" {
		return editorState{}
	}
	doc := pattern.child(textDocument)
	if doc == nil {
		return editorState{}
	}
	defer doc.release()
	full, ok := doc.text()
	if !ok {
		return editorState{}
	}
	if !verify {
		// Move the document end to the selection start to disambiguate
		// repeated text. Offsets below are UTF-8 byte indexes, not UIA units.
		if !doc.call(rangeMoveEndpoint, 1, uintptr(unsafe.Pointer(selected)), 0) {
			return editorState{}
		}
		prefix, ok := doc.text()
		if !ok || !strings.HasPrefix(full, prefix+s.selected) {
			return editorState{}
		}
		s.offset = len(prefix)
	}
	if fg, _, _ := procGetForegroundWindow.Call(); fg != hwnd {
		return editorState{}
	}
	s.id, s.pid, s.text, s.document = id, pid, full, sha256.Sum256([]byte(full))
	return
}
