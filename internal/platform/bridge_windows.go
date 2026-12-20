//go:build windows

package platform

import (
	"fmt"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"
	"unicode"
	"unicode/utf16"
	"unsafe"
)

var (
	kernel32 = syscall.NewLazyDLL("kernel32.dll")
	sysDir   = systemDirectory()

	user32  = systemDLL("user32.dll")
	gdi32   = systemDLL("gdi32.dll")
	shell32 = systemDLL("shell32.dll")
	shcore  = systemDLL("shcore.dll")
	ole32   = systemDLL("ole32.dll")
)

func systemDirectory() string {
	buf := make([]uint16, syscall.MAX_PATH)
	n, _, _ := kernel32.NewProc("GetSystemDirectoryW").Call(uintptr(unsafe.Pointer(&buf[0])), uintptr(len(buf)))
	if n == 0 || int(n) > len(buf) {
		return `C:\Windows\System32`
	}
	return syscall.UTF16ToString(buf[:n])
}

func systemDLL(name string) *syscall.LazyDLL { return syscall.NewLazyDLL(sysDir + `\` + name) }
func hasProc(p *syscall.LazyProc) bool     { return p.Find() == nil }

var (
	procGetCurrentProcessId         = kernel32.NewProc("GetCurrentProcessId")
	procGetCurrentThreadId          = kernel32.NewProc("GetCurrentThreadId")
	procOpenProcess                 = kernel32.NewProc("OpenProcess")
	procCloseHandle                 = kernel32.NewProc("CloseHandle")
	procQueryFullProcessImageNameW  = kernel32.NewProc("QueryFullProcessImageNameW")
	procGlobalAlloc                 = kernel32.NewProc("GlobalAlloc")
	procGlobalFree                  = kernel32.NewProc("GlobalFree")
	procGlobalLock                  = kernel32.NewProc("GlobalLock")
	procGlobalUnlock                = kernel32.NewProc("GlobalUnlock")
	procGlobalSize                  = kernel32.NewProc("GlobalSize")
	procCreateWaitableTimerExW      = kernel32.NewProc("CreateWaitableTimerExW")
	procSetWaitableTimer            = kernel32.NewProc("SetWaitableTimer")
	procWaitForSingleObject         = kernel32.NewProc("WaitForSingleObject")

	procGetForegroundWindow         = user32.NewProc("GetForegroundWindow")
	procGetWindowThreadProcessId    = user32.NewProc("GetWindowThreadProcessId")
	procGetGUIThreadInfo            = user32.NewProc("GetGUIThreadInfo")
	procGetClassNameW               = user32.NewProc("GetClassNameW")
	procGetWindowTextW              = user32.NewProc("GetWindowTextW")
	procGetWindowTextLengthW        = user32.NewProc("GetWindowTextLengthW")
	procGetWindowLongPtrW           = user32.NewProc("GetWindowLongPtrW")
	procSendMessageTimeoutW         = user32.NewProc("SendMessageTimeoutW")
	procIsWindow                    = user32.NewProc("IsWindow")
	procIsWindowVisible             = user32.NewProc("IsWindowVisible")
	procWindowFromPoint             = user32.NewProc("WindowFromPoint")
	procGetAncestor                 = user32.NewProc("GetAncestor")
	procGetCursorPos                = user32.NewProc("GetCursorPos")
	procSetWindowPos                = user32.NewProc("SetWindowPos")
	procSetWindowsHookExW           = user32.NewProc("SetWindowsHookExW")
	procUnhookWindowsHookEx         = user32.NewProc("UnhookWindowsHookEx")
	procCallNextHookEx              = user32.NewProc("CallNextHookEx")
	procGetMessageW                 = user32.NewProc("GetMessageW")
	procTranslateMessage            = user32.NewProc("TranslateMessage")
	procDispatchMessageW            = user32.NewProc("DispatchMessageW")
	procPostThreadMessageW          = user32.NewProc("PostThreadMessageW")
	procGetDoubleClickTime          = user32.NewProc("GetDoubleClickTime")
	procMonitorFromPoint            = user32.NewProc("MonitorFromPoint")
	procGetMonitorInfoW             = user32.NewProc("GetMonitorInfoW")
	procEnumDisplayMonitors         = user32.NewProc("EnumDisplayMonitors")
	procGetSystemMetrics            = user32.NewProc("GetSystemMetrics")
	procGetAsyncKeyState            = user32.NewProc("GetAsyncKeyState")
	procSendInput                   = user32.NewProc("SendInput")
	procOpenClipboard               = user32.NewProc("OpenClipboard")
	procCloseClipboard              = user32.NewProc("CloseClipboard")
	procEmptyClipboard              = user32.NewProc("EmptyClipboard")
	procGetClipboardData            = user32.NewProc("GetClipboardData")
	procSetClipboardData            = user32.NewProc("SetClipboardData")
	procEnumClipboardFormats        = user32.NewProc("EnumClipboardFormats")
	procCountClipboardFormats       = user32.NewProc("CountClipboardFormats")
	procGetClipboardSequenceNumber  = user32.NewProc("GetClipboardSequenceNumber")
	procIsClipboardFormatAvailable  = user32.NewProc("IsClipboardFormatAvailable")

	procGetDpiForMonitor = shcore.NewProc("GetDpiForMonitor")
	procShellExecuteW    = shell32.NewProc("ShellExecuteW")
)

const (
	processQueryLimitedInfo = 0x1000

	gwlStyle int32 = -16

	wsExTopmost    = 0x00000008
	wsExToolWindow = 0x00000080

	esPassword = 0x0020
	esReadOnly = 0x0800

	wmGetText       = 0x000D
	wmGetTextLength = 0x000E
	wmQuit          = 0x0012
	emGetSel        = 0x00B0
	emSetSel        = 0x00B1
	emReplaceSel    = 0x00C2
	emGetPassChar   = 0x00D2
	smtoAbortIfHung = 0x0002

	gaRoot = 2

	whMouseLL            = 14
	wmLButtonDown        = 0x0201
	wmLButtonUp          = 0x0202
	wmRButtonDown        = 0x0204
	wmMButtonDown        = 0x0207
	wmXButtonDown        = 0x020B
	llmhfInjected        = 0x00000001
	llmhfLowerILInjected = 0x00000002

	monitorDefaultToNearest = 2
	mdtEffectiveDPI         = 0

	hwndTopmost   = ^uintptr(0)     // -1
	hwndNoTopmost = ^uintptr(0) - 1 // -2
	hwndBottom    = uintptr(1)

	swpNoSize     = 0x0001
	swpNoMove     = 0x0002
	swpNoActivate = 0x0010
	swShowNormal  = 1

	maxWin32TextUnits = 1 << 20

	createWaitableTimerHighRes = 0x00000002
	timerAllAccess             = 0x001F0003
	infiniteWait               = 0xFFFFFFFF
	dipCacheTTL                = 2 * time.Second
	maxExeCacheEntries         = 64
)

var (
	dipCacheMu sync.Mutex
	dipCache   winDIPSpace
	dipCacheAt time.Time

	exeCacheMu sync.Mutex
	exeCache   = map[uint32]string{}
)

// sleepHighRes sleeps with ~1ms precision on Windows 10 1803+ using a
// high-resolution waitable timer, falling back to time.Sleep if unavailable.
func sleepHighRes(d time.Duration) {
	if d <= 0 {
		return
	}
	if !hasProc(procCreateWaitableTimerExW) || !hasProc(procSetWaitableTimer) || !hasProc(procWaitForSingleObject) {
		time.Sleep(d)
		return
	}
	h, _, _ := procCreateWaitableTimerExW.Call(0, 0, createWaitableTimerHighRes, timerAllAccess)
	if h == 0 {
		time.Sleep(d)
		return
	}
	defer procCloseHandle.Call(h)
	// Relative due time in negative 100-nanosecond intervals.
	due := -d.Nanoseconds() / 100
	if due == 0 {
		due = -1
	}
	if r, _, _ := procSetWaitableTimer.Call(h, uintptr(unsafe.Pointer(&due)), 0, 0, 0, 0); r == 0 {
		time.Sleep(d)
		return
	}
	procWaitForSingleObject.Call(h, infiniteWait)
}

type w32Point struct{ X, Y int32 }
type w32Rect struct{ Left, Top, Right, Bottom int32 }

type w32Msg struct {
	HWnd    uintptr
	Message uint32
	WParam  uintptr
	LParam  uintptr
	Time    uint32
	Pt      w32Point
	Private uint32
}

type guiThreadInfo struct {
	CbSize        uint32
	Flags         uint32
	HwndActive    uintptr
	HwndFocus     uintptr
	HwndCapture   uintptr
	HwndMenuOwner uintptr
	HwndMoveSize  uintptr
	HwndCaret     uintptr
	RcCaret       w32Rect
}

type monitorInfo struct {
	Size    uint32
	Monitor w32Rect
	Work    w32Rect
	Flags   uint32
}

type msllHookStruct struct {
	Pt          w32Point
	MouseData   uint32
	Flags       uint32
	Time        uint32
	DwExtraInfo uintptr
}

type mouseEvent struct {
	msg  uint32
	pt   w32Point
	time uint32
}

type windowsBridge struct {
	mu             sync.RWMutex
	onMouseSelect  func(Point, bool, CapturedSelection)
	onClickOutside func()

	ignoredMu sync.RWMutex
	ignored   map[string]bool

	focusMu    sync.Mutex
	targetHwnd uintptr
	automation automationTarget
	targetID   uint64
	selStart   uint32
	innerStart int // UTF-16 offset within original
	innerEnd   int // UTF-16 offset within original
	original   string
	applied    string

	hookEnabled    atomic.Bool
	overlayVisible atomic.Bool
	selGen         atomic.Uint64

	monitorMu      sync.Mutex
	monitorRunning bool
	monitorTid     uint32
	monitorDone    chan struct{}
	workerDone     chan struct{}
	captureDone    chan struct{}
	eventsMu       sync.RWMutex
	events         chan mouseEvent
	captureReq     chan captureJob
}

type captureJob struct {
	gen    uint64
	pt     w32Point
	upward bool
}

var (
	activeWindows   *windowsBridge
	activeWindowsMu sync.RWMutex
)

var (
	mouseHookOnce sync.Once
	mouseHookCB   uintptr

	enumMonOnce sync.Once
	enumMonCB   uintptr
	enumMonMu   sync.Mutex
	enumMonOut  *[]winDisplay
)

func newBridge() Bridge {
	b := &windowsBridge{}
	b.hookEnabled.Store(true)
	activeWindowsMu.Lock()
	activeWindows = b
	activeWindowsMu.Unlock()
	return b
}

func (b *windowsBridge) SupportsNative() bool { return true }

func u16Ptr(s string) *uint16 {
	u, err := syscall.UTF16PtrFromString(s)
	if err != nil {
		u, _ = syscall.UTF16PtrFromString("")
	}
	return u
}

func nativePtr(addr uintptr) unsafe.Pointer {
	return *(*unsafe.Pointer)(unsafe.Pointer(&addr))
}

func packPoint(pt w32Point) uintptr {
	return uintptr(uint32(pt.X)) | uintptr(uint32(pt.Y))<<32
}

func ownPID() uint32 {
	pid, _, _ := procGetCurrentProcessId.Call()
	return uint32(pid)
}

func windowProcessExeByPID(pid uint32) string {
	if pid == 0 {
		return ""
	}
	exeCacheMu.Lock()
	if cached, ok := exeCache[pid]; ok {
		exeCacheMu.Unlock()
		return cached
	}
	exeCacheMu.Unlock()

	hProc, _, _ := procOpenProcess.Call(processQueryLimitedInfo, 0, uintptr(pid))
	if hProc == 0 {
		return ""
	}
	defer procCloseHandle.Call(hProc)
	var buf [1024]uint16
	sz := uint32(len(buf))
	r, _, _ := procQueryFullProcessImageNameW.Call(hProc, 0, uintptr(unsafe.Pointer(&buf[0])), uintptr(unsafe.Pointer(&sz)))
	if r == 0 || sz == 0 {
		return ""
	}
	exePath := syscall.UTF16ToString(buf[:sz])

	exeCacheMu.Lock()
	if len(exeCache) >= maxExeCacheEntries {
		clear(exeCache)
	}
	exeCache[pid] = exePath
	exeCacheMu.Unlock()
	return exePath
}

func windowTitleText(hwnd uintptr) string {
	n, _, _ := procGetWindowTextLengthW.Call(hwnd)
	if n == 0 || n > 256 {
		return ""
	}
	buf := make([]uint16, n+1)
	r, _, _ := procGetWindowTextW.Call(hwnd, uintptr(unsafe.Pointer(&buf[0])), uintptr(len(buf)))
	if r == 0 {
		return ""
	}
	return strings.TrimSpace(syscall.UTF16ToString(buf[:r]))
}

var knownAppNames = map[string]string{
	"notepad.exe":             "Notepad",
	"code.exe":                "VS Code",
	"code - insiders.exe":     "VS Code Insiders",
	"cursor.exe":              "Cursor",
	"zed.exe":                 "Zed",
	"chrome.exe":              "Chrome",
	"msedge.exe":              "Edge",
	"firefox.exe":             "Firefox",
	"brave.exe":               "Brave",
	"windowsterminal.exe":     "Windows Terminal",
	"cmd.exe":                 "Command Prompt",
	"powershell.exe":          "PowerShell",
	"pwsh.exe":                "PowerShell",
	"slack.exe":               "Slack",
	"discord.exe":             "Discord",
	"notion.exe":              "Notion",
	"obsidian.exe":            "Obsidian",
	"winword.exe":             "Word",
	"excel.exe":               "Excel",
	"powerpnt.exe":            "PowerPoint",
	"olk.exe":                 "Outlook",
	"outlook.exe":             "Outlook",
	"teams.exe":               "Teams",
	"ms-teams.exe":            "Teams",
	"sublime_text.exe":        "Sublime Text",
	"explorer.exe":            "File Explorer",
	"applicationframehost.exe": "Windows App",
}

func friendlyAppName(exePath, fallbackTitle string) (bundleID, appName string) {
	if exePath != "" {
		base := strings.ToLower(filepath.Base(exePath))
		bundleID = base
		if name, ok := knownAppNames[base]; ok {
			return bundleID, name
		}
		stem := strings.TrimSuffix(filepath.Base(exePath), filepath.Ext(exePath))
		if stem != "" {
			r := []rune(stem)
			r[0] = unicode.ToUpper(r[0])
			return bundleID, string(r)
		}
	}
	if fallbackTitle != "" {
		return bundleID, fallbackTitle
	}
	return bundleID, "Desktop"
}

func isSensitiveApp(bundleID string) bool {
	low := strings.ToLower(strings.TrimSpace(bundleID))
	if low == "" {
		return false
	}
	for _, s := range []string{
		"1password", "bitwarden", "keepass", "keepassxc",
		"lastpass", "dashlane", "enpass", "roboform", "credentialuibroker",
	} {
		if strings.Contains(low, s) {
			return true
		}
	}
	return false
}

func normalizeIgnoredBundles(bundleIDs []string) map[string]bool {
	if len(bundleIDs) == 0 {
		return nil
	}
	out := make(map[string]bool, len(bundleIDs))
	for _, id := range bundleIDs {
		low := strings.ToLower(strings.TrimSpace(id))
		if low != "" {
			out[low] = true
		}
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

func (b *windowsBridge) SetIgnoredBundles(bundleIDs []string) {
	next := normalizeIgnoredBundles(bundleIDs)
	b.ignoredMu.Lock()
	b.ignored = next
	b.ignoredMu.Unlock()
}

func (b *windowsBridge) isIgnoredApp(bundleID string) bool {
	low := strings.ToLower(strings.TrimSpace(bundleID))
	if low == "" {
		return false
	}
	b.ignoredMu.RLock()
	ignored := b.ignored != nil && b.ignored[low]
	b.ignoredMu.RUnlock()
	return ignored
}

func sendMsgTimeout(hwnd uintptr, msg uint32, wp, lp uintptr) (uintptr, bool) {
	var res uintptr
	r, _, _ := procSendMessageTimeoutW.Call(hwnd, uintptr(msg), wp, lp, smtoAbortIfHung, 60, uintptr(unsafe.Pointer(&res)))
	return res, r != 0
}

func controlClassName(hwnd uintptr) string {
	var buf [64]uint16
	n, _, _ := procGetClassNameW.Call(hwnd, uintptr(unsafe.Pointer(&buf[0])), uintptr(len(buf)))
	if n == 0 {
		return ""
	}
	return syscall.UTF16ToString(buf[:n])
}

func isWin32EditClass(className string) bool {
	low := strings.ToLower(className)
	return low == "edit" || strings.Contains(low, "richedit")
}

func windowLong(hwnd uintptr, index int32) uintptr {
	r, _, _ := procGetWindowLongPtrW.Call(hwnd, uintptr(index))
	return r
}

func isPasswordControl(hwnd uintptr) bool {
	if windowLong(hwnd, gwlStyle)&esPassword != 0 {
		return true
	}
	if ch, ok := sendMsgTimeout(hwnd, emGetPassChar, 0, 0); ok && ch != 0 {
		return true
	}
	return false
}

func isEditableWin32Control(hwnd uintptr) bool {
	if hwnd == 0 || !isWin32EditClass(controlClassName(hwnd)) || isPasswordControl(hwnd) {
		return false
	}
	return windowLong(hwnd, gwlStyle)&esReadOnly == 0
}

func readWin32Selection(hwnd uintptr) (full []uint16, selStart, selEnd uint32, selected string, editable, ok bool) {
	if hwnd == 0 || !isWin32EditClass(controlClassName(hwnd)) || isPasswordControl(hwnd) {
		return nil, 0, 0, "", false, false
	}
	var start, end uint32
	if _, sent := sendMsgTimeout(hwnd, emGetSel, uintptr(unsafe.Pointer(&start)), uintptr(unsafe.Pointer(&end))); !sent {
		return nil, 0, 0, "", false, false
	}
	if end <= start {
		return nil, 0, 0, "", false, false
	}
	n, sent := sendMsgTimeout(hwnd, wmGetTextLength, 0, 0)
	if !sent || n == 0 || n > maxWin32TextUnits {
		return nil, 0, 0, "", false, false
	}
	buf := make([]uint16, int(n)+1)
	got, sent := sendMsgTimeout(hwnd, wmGetText, uintptr(len(buf)), uintptr(unsafe.Pointer(&buf[0])))
	if !sent || got == 0 {
		return nil, 0, 0, "", false, false
	}
	units := buf[:int(got)]
	if int(end) > len(units) {
		return nil, 0, 0, "", false, false
	}
	raw := string(utf16.Decode(units[start:end]))
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return nil, 0, 0, "", false, false
	}
	editable = windowLong(hwnd, gwlStyle)&esReadOnly == 0
	return units, start, end, trimmed, editable, true
}

func computeTrimBounds(original string) (trimmed string, innerStartUTF16, innerEndUTF16 int, ok bool) {
	trimmed = strings.Trim(original, " \t\r\n")
	if trimmed == "" {
		return "", 0, 0, false
	}
	idx := strings.Index(original, trimmed)
	if idx < 0 {
		return "", 0, 0, false
	}
	prefix := utf16.Encode([]rune(original[:idx]))
	body := utf16.Encode([]rune(trimmed))
	return trimmed, len(prefix), len(prefix) + len(body), true
}

func replaceUTF16Inner(original string, innerStart, innerEnd int, replacement string) (string, bool) {
	u := utf16.Encode([]rune(original))
	if innerStart < 0 || innerEnd < innerStart || innerEnd > len(u) {
		return "", false
	}
	rep := utf16.Encode([]rune(replacement))
	out := make([]uint16, 0, len(u)-(innerEnd-innerStart)+len(rep))
	out = append(out, u[:innerStart]...)
	out = append(out, rep...)
	out = append(out, u[innerEnd:]...)
	return string(utf16.Decode(out)), true
}

func (b *windowsBridge) rememberSelection(hwnd uintptr, units []uint16, start, end uint32, source string, editable bool, target automationTarget) uint64 {
	if !editable || int(end) > len(units) || end <= start {
		return 0
	}
	original := string(utf16.Decode(units[start:end]))
	trimmed, innerStart, innerEnd, ok := computeTrimBounds(original)
	if !ok || trimmed != source {
		return 0
	}
	b.focusMu.Lock()
	b.targetHwnd = hwnd
	b.automation = target
	b.selStart = start
	b.innerStart = innerStart
	b.innerEnd = innerEnd
	b.original = original
	b.applied = ""
	b.targetID++
	token := b.targetID
	b.focusMu.Unlock()
	return token
}

func (b *windowsBridge) tryFocusedEditSelection(fgThread uint32, fgHwnd uintptr) (text string, targetID uint64) {
	var gui guiThreadInfo
	gui.CbSize = uint32(unsafe.Sizeof(gui))
	r, _, _ := procGetGUIThreadInfo.Call(uintptr(fgThread), uintptr(unsafe.Pointer(&gui)))
	focusHwnd := fgHwnd
	if r != 0 && gui.HwndFocus != 0 {
		focusHwnd = gui.HwndFocus
	}
	units, start, end, trimmed, editable, ok := readWin32Selection(focusHwnd)
	if !ok {
		return "", 0
	}
	return trimmed, b.rememberSelection(focusHwnd, units, start, end, trimmed, editable, automationTarget{})
}

func (b *windowsBridge) captureSelectionInternal(allowClipboardFallback, skipIgnored bool) CapturedSelection {
	fg, _, _ := procGetForegroundWindow.Call()
	if fg == 0 {
		return CapturedSelection{}
	}
	var pid uint32
	tid, _, _ := procGetWindowThreadProcessId.Call(fg, uintptr(unsafe.Pointer(&pid)))
	if pid == 0 || pid == ownPID() {
		return CapturedSelection{}
	}
	exePath := windowProcessExeByPID(pid)
	bundleID, appName := friendlyAppName(exePath, windowTitleText(fg))
	if isSensitiveApp(bundleID) || (skipIgnored && b.isIgnoredApp(bundleID)) {
		return CapturedSelection{}
	}

	text, target := b.tryFocusedEditSelection(uint32(tid), fg)
	if text == "" && allowClipboardFallback {
		editor := readEditor(fg, false)
		if current, _, _ := procGetForegroundWindow.Call(); current != fg || editor.password {
			return CapturedSelection{}
		}
		if editor.id != "" {
			text = strings.TrimSpace(editor.selected)
			units := utf16.Encode([]rune(editor.selected))
			target = b.rememberSelection(fg, units, 0, uint32(len(units)), text, true, editor.automationTarget)
		} else {
			text = copyViaClipboard()
		}
	}
	return CapturedSelection{
		Text:     text,
		AppName:  appName,
		BundleID: bundleID,
		Writable: target != 0,
		TargetID: target,
	}
}

func (b *windowsBridge) CaptureSelection(allowClipboardFallback bool) CapturedSelection {
	return b.captureSelectionInternal(allowClipboardFallback, false)
}

func (b *windowsBridge) ReleaseTarget(targetID uint64) {
	if targetID == 0 {
		return
	}
	b.focusMu.Lock()
	if targetID == b.targetID {
		b.targetHwnd = 0
		b.automation = automationTarget{}
		b.original = ""
		b.applied = ""
		b.targetID++
	}
	b.focusMu.Unlock()
}

func (b *windowsBridge) ReplaceText(targetID uint64, source, result string, undo bool) bool {
	if targetID == 0 || source == "" || result == "" {
		return false
	}
	b.focusMu.Lock()
	if targetID != b.targetID || b.targetHwnd == 0 || undo != (b.applied != "") {
		b.focusMu.Unlock()
		return false
	}
	if b.automation.id != "" {
		hwnd, target, original := b.targetHwnd, b.automation, b.original
		replacement, ok := replaceUTF16Inner(original, b.innerStart, b.innerEnd, result)
		b.focusMu.Unlock()
		return !undo && ok && strings.TrimSpace(original) == source && b.replaceEditor(targetID, hwnd, target, original, replacement)
	}
	defer b.focusMu.Unlock()
	if r, _, _ := procIsWindow.Call(b.targetHwnd); r == 0 || !isEditableWin32Control(b.targetHwnd) {
		return false
	}
	origUnits := utf16.Encode([]rune(b.original))
	if b.innerStart < 0 || b.innerEnd < b.innerStart || b.innerEnd > len(origUnits) {
		return false
	}
	if string(utf16.Decode(origUnits[b.innerStart:b.innerEnd])) != source {
		return false
	}
	replacement, ok := replaceUTF16Inner(b.original, b.innerStart, b.innerEnd, result)
	if !ok || (undo && replacement != b.applied) {
		return false
	}

	expected := b.original
	if undo {
		expected = b.applied
	}
	expectedUnits := utf16.Encode([]rune(expected))
	wantStart := b.selStart
	wantEnd := wantStart + uint32(len(expectedUnits))

	n, sent := sendMsgTimeout(b.targetHwnd, wmGetTextLength, 0, 0)
	if !sent || int(wantEnd) > int(n) || n > maxWin32TextUnits {
		return false
	}
	buf := make([]uint16, int(n)+1)
	got, sent := sendMsgTimeout(b.targetHwnd, wmGetText, uintptr(len(buf)), uintptr(unsafe.Pointer(&buf[0])))
	if !sent || int(wantEnd) > int(got) {
		return false
	}
	if string(utf16.Decode(buf[wantStart:wantEnd])) != expected {
		return false
	}

	var curStart, curEnd uint32
	if _, sent := sendMsgTimeout(b.targetHwnd, emGetSel, uintptr(unsafe.Pointer(&curStart)), uintptr(unsafe.Pointer(&curEnd))); !sent {
		return false
	}
	if curStart != wantStart || curEnd != wantEnd {
		if !undo || curStart != curEnd || curStart != wantEnd {
			return false
		}
		if _, sent := sendMsgTimeout(b.targetHwnd, emSetSel, uintptr(wantStart), uintptr(wantEnd)); !sent {
			return false
		}
	}

	next := replacement
	if undo {
		next = b.original
	}
	nextU16 := utf16.Encode([]rune(next))
	nextPtr := u16Ptr(next)
	if _, sent := sendMsgTimeout(b.targetHwnd, emReplaceSel, 1, uintptr(unsafe.Pointer(nextPtr))); !sent {
		return false
	}
	if undo {
		newEnd := wantStart + uint32(len(origUnits))
		_, _ = sendMsgTimeout(b.targetHwnd, emSetSel, uintptr(wantStart), uintptr(newEnd))
		b.applied = ""
	} else {
		newEnd := wantStart + uint32(len(nextU16))
		_, _ = sendMsgTimeout(b.targetHwnd, emSetSel, uintptr(wantStart), uintptr(newEnd))
		b.applied = replacement
	}
	return true
}

// ---- Display / DIP Space (mirrors mygo/internal/windows/dips.go) ----

type winDisplay struct {
	bounds w32Rect
	work   w32Rect
	dpi    int
}

type winDIPSpace struct {
	displays []winDisplay
	minDPI   int
}

func floorDiv(a, b int) int {
	q := a / b
	if a%b != 0 && a < 0 {
		q--
	}
	return q
}

func scaledInt(v, num, den int) int { return floorDiv(2*v*num+den, 2*den) }

func newWinDIPSpace(displays []winDisplay, fallback int) winDIPSpace {
	if fallback <= 0 {
		fallback = 96
	}
	s := winDIPSpace{minDPI: fallback}
	for _, d := range displays {
		if d.dpi <= 0 {
			d.dpi = fallback
		}
		s.displays = append(s.displays, d)
	}
	for i, d := range s.displays {
		if i == 0 || d.dpi < s.minDPI {
			s.minDPI = d.dpi
		}
	}
	return s
}

func (s winDIPSpace) origin(i int) (px, dip Point, dpi int) {
	if i < 0 || i >= len(s.displays) {
		return Point{}, Point{}, s.minDPI
	}
	d := s.displays[i]
	px = Point{X: int(d.bounds.Left), Y: int(d.bounds.Top)}
	dip = Point{X: scaledInt(px.X, 96, s.minDPI), Y: scaledInt(px.Y, 96, s.minDPI)}
	return px, dip, d.dpi
}

func (s winDIPSpace) displayForPixel(x, y int) int {
	best := -1
	var bestDist int64 = -1
	for i, d := range s.displays {
		if x >= int(d.bounds.Left) && x < int(d.bounds.Right) && y >= int(d.bounds.Top) && y < int(d.bounds.Bottom) {
			return i
		}
		dx := int64(max(0, max(int(d.bounds.Left)-x, x-int(d.bounds.Right)+1)))
		dy := int64(max(0, max(int(d.bounds.Top)-y, y-int(d.bounds.Bottom)+1)))
		dist := dx*dx + dy*dy
		if best < 0 || dist < bestDist {
			best = i
			bestDist = dist
		}
	}
	return best
}

func (s winDIPSpace) pointToDIP(x, y int) Point {
	i := s.displayForPixel(x, y)
	px, dip, dpi := s.origin(i)
	return Point{
		X: dip.X + floorDiv((x-px.X)*96, dpi),
		Y: dip.Y + floorDiv((y-px.Y)*96, dpi),
	}
}

func (s winDIPSpace) dpiAtPixel(x, y int) int {
	_, _, dpi := s.origin(s.displayForPixel(x, y))
	return dpi
}

func enumMonitorCallback(hMon, _, _, _ uintptr) uintptr {
	var mi monitorInfo
	mi.Size = uint32(unsafe.Sizeof(mi))
	if r, _, _ := procGetMonitorInfoW.Call(hMon, uintptr(unsafe.Pointer(&mi))); r != 0 {
		dpi := 96
		if hasProc(procGetDpiForMonitor) {
			var dx, dy uint32
			if hr, _, _ := procGetDpiForMonitor.Call(hMon, mdtEffectiveDPI, uintptr(unsafe.Pointer(&dx)), uintptr(unsafe.Pointer(&dy))); hr == 0 && dx > 0 {
				dpi = int(dx)
			}
		}
		if enumMonOut != nil {
			*enumMonOut = append(*enumMonOut, winDisplay{
				bounds: mi.Monitor,
				work:   mi.Work,
				dpi:    dpi,
			})
		}
	}
	return 1
}

func currentDIPSpace() winDIPSpace {
	dipCacheMu.Lock()
	if !dipCacheAt.IsZero() && time.Since(dipCacheAt) < dipCacheTTL && len(dipCache.displays) > 0 {
		cached := dipCache
		dipCacheMu.Unlock()
		return cached
	}
	dipCacheMu.Unlock()

	enumMonOnce.Do(func() {
		enumMonCB = syscall.NewCallback(enumMonitorCallback)
	})
	enumMonMu.Lock()
	var displays []winDisplay
	enumMonOut = &displays
	procEnumDisplayMonitors.Call(0, 0, enumMonCB, 0)
	enumMonOut = nil
	enumMonMu.Unlock()
	space := newWinDIPSpace(displays, 96)

	dipCacheMu.Lock()
	dipCache = space
	dipCacheAt = time.Now()
	dipCacheMu.Unlock()
	return space
}

func isOwnWindowAt(pt w32Point) bool {
	hwnd, _, _ := procWindowFromPoint.Call(packPoint(pt))
	if hwnd == 0 {
		return false
	}
	root, _, _ := procGetAncestor.Call(hwnd, gaRoot)
	if root != 0 {
		hwnd = root
	}
	if vis, _, _ := procIsWindowVisible.Call(hwnd); vis == 0 {
		return false
	}
	var pid uint32
	procGetWindowThreadProcessId.Call(hwnd, uintptr(unsafe.Pointer(&pid)))
	return pid != 0 && pid == ownPID()
}

func inWorkArea(pt w32Point) bool {
	mon, _, _ := procMonitorFromPoint.Call(packPoint(pt), monitorDefaultToNearest)
	if mon == 0 {
		return false
	}
	var mi monitorInfo
	mi.Size = uint32(unsafe.Sizeof(mi))
	if r, _, _ := procGetMonitorInfoW.Call(mon, uintptr(unsafe.Pointer(&mi))); r == 0 {
		return false
	}
	return pt.X >= mi.Work.Left && pt.X < mi.Work.Right && pt.Y >= mi.Work.Top && pt.Y < mi.Work.Bottom
}

func lowLevelMouseCallback(nCode int32, wParam, lParam uintptr) uintptr {
	if nCode >= 0 && lParam != 0 {
		ms := (*msllHookStruct)(nativePtr(lParam))
		if ms.Flags&(llmhfInjected|llmhfLowerILInjected) == 0 {
			activeWindowsMu.RLock()
			b := activeWindows
			activeWindowsMu.RUnlock()
			if b != nil && (b.hookEnabled.Load() || b.overlayVisible.Load()) {
				switch uint32(wParam) {
				case wmLButtonDown, wmLButtonUp, wmRButtonDown, wmMButtonDown, wmXButtonDown:
					b.eventsMu.RLock()
					if b.events != nil {
						select {
						case b.events <- mouseEvent{msg: uint32(wParam), pt: ms.Pt, time: ms.Time}:
						default:
						}
					}
					b.eventsMu.RUnlock()
				}
			}
		}
	}
	r, _, _ := procCallNextHookEx.Call(0, uintptr(nCode), wParam, lParam)
	return r
}

func (b *windowsBridge) StartMouseMonitor(onSelect func(Point, bool, CapturedSelection), onClickOutside func()) bool {
	b.mu.Lock()
	b.onMouseSelect = onSelect
	b.onClickOutside = onClickOutside
	b.mu.Unlock()

	b.monitorMu.Lock()
	defer b.monitorMu.Unlock()
	if b.monitorRunning {
		return true
	}
	mouseHookOnce.Do(func() {
		mouseHookCB = syscall.NewCallback(lowLevelMouseCallback)
	})

	events := make(chan mouseEvent, 128)
	captureReq := make(chan captureJob, 16)
	workerDone := make(chan struct{})
	captureDone := make(chan struct{})
	monitorDone := make(chan struct{})
	ready := make(chan uint32, 1)

	b.eventsMu.Lock()
	b.events = events
	b.eventsMu.Unlock()
	b.captureReq = captureReq
	b.workerDone = workerDone
	b.captureDone = captureDone
	b.monitorDone = monitorDone

	go b.runCaptureWorker(captureReq, captureDone)
	go b.runMouseEventWorker(events, captureReq, workerDone)
	go func() {
		runtime.LockOSThread()
		defer runtime.UnlockOSThread()
		defer close(monitorDone)

		tid, _, _ := procGetCurrentThreadId.Call()
		hMod, _, _ := procGetModuleHandleW.Call(0)
		hhook, _, _ := procSetWindowsHookExW.Call(whMouseLL, mouseHookCB, hMod, 0)
		if hhook == 0 {
			ready <- 0
			return
		}
		ready <- uint32(tid)
		var m w32Msg
		for {
			r, _, _ := procGetMessageW.Call(uintptr(unsafe.Pointer(&m)), 0, 0, 0)
			if int32(r) <= 0 {
				break
			}
			procTranslateMessage.Call(uintptr(unsafe.Pointer(&m)))
			procDispatchMessageW.Call(uintptr(unsafe.Pointer(&m)))
		}
		procUnhookWindowsHookEx.Call(hhook)
	}()

	tid := <-ready
	if tid == 0 {
		b.eventsMu.Lock()
		b.events = nil
		close(events)
		b.eventsMu.Unlock()
		<-workerDone
		close(captureReq)
		<-captureDone
		b.captureReq = nil
		return false
	}
	b.monitorTid = tid
	b.monitorRunning = true
	return true
}

func (b *windowsBridge) StopMouseMonitor() {
	stopOCRWorker()
	b.monitorMu.Lock()
	running := b.monitorRunning
	tid := b.monitorTid
	monitorDone := b.monitorDone
	workerDone := b.workerDone
	captureDone := b.captureDone
	captureReq := b.captureReq
	b.monitorRunning = false
	b.monitorTid = 0
	b.captureReq = nil
	b.monitorMu.Unlock()

	if running {
		if tid != 0 {
			procPostThreadMessageW.Call(uintptr(tid), wmQuit, 0, 0)
		}
		if monitorDone != nil {
			<-monitorDone
		}
		b.eventsMu.Lock()
		events := b.events
		b.events = nil
		if events != nil {
			close(events)
		}
		b.eventsMu.Unlock()
		if workerDone != nil {
			<-workerDone
		}
		if captureReq != nil {
			close(captureReq)
		}
		if captureDone != nil {
			<-captureDone
		}
	}

	b.mu.Lock()
	b.onMouseSelect = nil
	b.onClickOutside = nil
	b.mu.Unlock()
}

func (b *windowsBridge) runMouseEventWorker(events <-chan mouseEvent, captureReq chan<- captureJob, done chan<- struct{}) {
	defer close(done)
	var (
		isDown     bool
		downPt     w32Point
		downTime   uint32
		lastUpPt   w32Point
		lastUpTime uint32
	)
	for ev := range events {
		hookOn := b.hookEnabled.Load()
		overlayOn := b.overlayVisible.Load()
		if !hookOn && !overlayOn {
			continue
		}
		own := isOwnWindowAt(ev.pt)
		switch ev.msg {
		case wmLButtonDown:
			b.selGen.Add(1)
			if overlayOn && !own {
				b.emitClickOutside()
			}
			isDown = true
			downPt = ev.pt
			downTime = ev.time
		case wmRButtonDown, wmMButtonDown, wmXButtonDown:
			if overlayOn && !own {
				b.emitClickOutside()
			}
		case wmLButtonUp:
			if isDown {
				isDown = false
				if hookOn && !own && inWorkArea(ev.pt) {
					dpi := currentDIPSpace().dpiAtPixel(int(ev.pt.X), int(ev.pt.Y))
					if dpi <= 0 {
						dpi = 96
					}
					dx := float64(int(ev.pt.X)-int(downPt.X)) * 96 / float64(dpi)
					dy := float64(int(ev.pt.Y)-int(downPt.Y)) * 96 / float64(dpi)
					dt := ev.time - downTime
					dragSel := (dx*dx+dy*dy >= 12.0*12.0) && dt >= 50 && dt <= 10000

					ux := float64(int(ev.pt.X)-int(lastUpPt.X)) * 96 / float64(dpi)
					uy := float64(int(ev.pt.Y)-int(lastUpPt.Y)) * 96 / float64(dpi)
					udt := ev.time - lastUpTime
					dblMs, _, _ := procGetDoubleClickTime.Call()
					if dblMs == 0 {
						dblMs = 500
					}
					dblSel := lastUpTime != 0 && udt <= uint32(dblMs) && (ux*ux+uy*uy <= 6.0*6.0) && dt < 300

					if dragSel || dblSel {
						upward := dragSel && dy < -8.0 // Windows Y grows downward
						gen := b.selGen.Add(1)
						select {
						case captureReq <- captureJob{gen: gen, pt: ev.pt, upward: upward}:
						default:
						}
					}
				}
				lastUpPt = ev.pt
				lastUpTime = ev.time
			}
		}
	}
}

func (b *windowsBridge) runCaptureWorker(jobs <-chan captureJob, done chan<- struct{}) {
	defer close(done)
	for job := range jobs {
		// Fast path for native Win32 edit controls: try after 12ms before waiting the full 45ms.
		sleepHighRes(12 * time.Millisecond)
		if b.selGen.Load() != job.gen {
			continue
		}
		sel := b.captureSelectionInternal(false, true)
		if strings.TrimSpace(sel.Text) == "" {
			sleepHighRes(33 * time.Millisecond)
			if b.selGen.Load() != job.gen {
				continue
			}
			sel = b.captureSelectionInternal(true, true)
		}
		if strings.TrimSpace(sel.Text) != "" && b.selGen.Load() == job.gen {
			dipPt := currentDIPSpace().pointToDIP(int(job.pt.X), int(job.pt.Y))
			b.emitMouseSelect(dipPt, job.upward, sel)
		} else {
			b.ReleaseTarget(sel.TargetID)
		}
	}
}

func (b *windowsBridge) emitClickOutside() {
	b.mu.RLock()
	cb := b.onClickOutside
	b.mu.RUnlock()
	if cb != nil {
		cb()
	}
}

func (b *windowsBridge) emitMouseSelect(pt Point, upward bool, sel CapturedSelection) {
	b.mu.RLock()
	cb := b.onMouseSelect
	b.mu.RUnlock()
	if cb != nil {
		cb(pt, upward, sel)
	}
}

func (b *windowsBridge) SetMouseMonitorEnabled(enabled bool) {
	b.hookEnabled.Store(enabled)
	if !enabled {
		b.selGen.Add(1)
	}
}

func (b *windowsBridge) SetOverlayVisible(visible bool) {
	b.overlayVisible.Store(visible)
}

func (b *windowsBridge) CursorPos() Point {
	var pt w32Point
	procGetCursorPos.Call(uintptr(unsafe.Pointer(&pt)))
	return currentDIPSpace().pointToDIP(int(pt.X), int(pt.Y))
}

func (b *windowsBridge) SetDesktopLevel(window uintptr, desktop bool) {
	if window == 0 {
		return
	}
	if desktop {
		// Clear WS_EX_TOPMOST first, then push to the bottom of the non-topmost z-order.
		procSetWindowPos.Call(window, hwndNoTopmost, 0, 0, 0, 0, swpNoMove|swpNoSize|swpNoActivate)
		procSetWindowPos.Call(window, hwndBottom, 0, 0, 0, 0, swpNoMove|swpNoSize|swpNoActivate)
		return
	}
	procSetWindowPos.Call(window, hwndTopmost, 0, 0, 0, 0, swpNoMove|swpNoSize|swpNoActivate)
}

func (b *windowsBridge) AccessibilityTrusted() bool  { return true }
func (b *windowsBridge) RequestAccessibility()       {}
func (b *windowsBridge) ScreenCaptureTrusted() bool  { return true }
func (b *windowsBridge) RequestScreenCapture()       {}

func (b *windowsBridge) OpenPath(path string, line int) error {
	path, err := resolvePath(path)
	if err != nil {
		return err
	}
	if line > 0 {
		if codePath, err := exec.LookPath("code"); err == nil {
			cmd := exec.Command(codePath, "--goto", fmt.Sprintf("%s:%d", path, line))
			cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true}
			if out, err := cmd.CombinedOutput(); err != nil {
				if msg := strings.TrimSpace(string(out)); msg != "" {
					return fmt.Errorf("open: %s", msg)
				}
				return err
			}
			return nil
		}
	}
	r, _, err := procShellExecuteW.Call(0, uintptr(unsafe.Pointer(u16Ptr("open"))), uintptr(unsafe.Pointer(u16Ptr(path))), 0, 0, swShowNormal)
	if r <= 32 {
		return fmt.Errorf("open %s: shell error %d (%v)", path, r, err)
	}
	return nil
}
