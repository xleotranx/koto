//go:build windows

package platform

import (
	"bufio"
	"encoding/base64"
	"encoding/binary"
	"errors"
	"io"
	"os"
	"os/exec"
	"runtime"
	"strings"
	"sync"
	"syscall"
	"time"
	"unsafe"
)

var (
	procGetModuleHandleW = kernel32.NewProc("GetModuleHandleW")

	procGetDC            = user32.NewProc("GetDC")
	procReleaseDC        = user32.NewProc("ReleaseDC")
	procRegisterClassExW = user32.NewProc("RegisterClassExW")
	procCreateWindowExW  = user32.NewProc("CreateWindowExW")
	procDestroyWindow    = user32.NewProc("DestroyWindow")
	procDefWindowProcW   = user32.NewProc("DefWindowProcW")
	procBeginPaint       = user32.NewProc("BeginPaint")
	procEndPaint         = user32.NewProc("EndPaint")
	procInvalidateRect   = user32.NewProc("InvalidateRect")
	procLoadCursorW      = user32.NewProc("LoadCursorW")
	procSetCapture       = user32.NewProc("SetCapture")
	procReleaseCapture   = user32.NewProc("ReleaseCapture")
	procShowWindow       = user32.NewProc("ShowWindow")
	procUpdateWindow     = user32.NewProc("UpdateWindow")
	procPostQuitMessage  = user32.NewProc("PostQuitMessage")
	procFrameRect        = user32.NewProc("FrameRect")

	procCreateCompatibleDC = gdi32.NewProc("CreateCompatibleDC")
	procDeleteDC           = gdi32.NewProc("DeleteDC")
	procCreateDIBSection   = gdi32.NewProc("CreateDIBSection")
	procCreateSolidBrush   = gdi32.NewProc("CreateSolidBrush")
	procSelectObject       = gdi32.NewProc("SelectObject")
	procDeleteObject       = gdi32.NewProc("DeleteObject")
	procBitBlt             = gdi32.NewProc("BitBlt")
)

const (
	smXVirtualScreen  = 76
	smYVirtualScreen  = 77
	smCxVirtualScreen = 78
	smCyVirtualScreen = 79

	wsPopup   = 0x80000000
	wsVisible = 0x10000000

	wmDestroy     = 0x0002
	wmPaint       = 0x000F
	wmEraseBkgnd  = 0x0014
	wmKeyDown     = 0x0100
	wmLButtonUpOC = 0x0202
	wmMouseMove   = 0x0200
	wmRButtonUp   = 0x0205

	vkEscape = 0x1B

	idcCross = 32515

	srcCopy    = 0x00CC0020
	captureBlt = 0x40000000
	dibRGB     = 0

	ocrWorkerIdleTimeout = 2 * time.Minute
)

type bitmapInfoHeader struct {
	Size          uint32
	Width         int32
	Height        int32
	Planes        uint16
	BitCount      uint16
	Compression   uint32
	SizeImage     uint32
	XPelsPerMeter int32
	YPelsPerMeter int32
	ClrUsed       uint32
	ClrImportant  uint32
}

type bitmapInfo struct {
	Header bitmapInfoHeader
	Colors [1]uint32
}

type wndClassExW struct {
	Size       uint32
	Style      uint32
	WndProc    uintptr
	ClsExtra   int32
	WndExtra   int32
	Instance   uintptr
	Icon       uintptr
	Cursor     uintptr
	Background uintptr
	MenuName   *uint16
	ClassName  *uint16
	IconSm     uintptr
}

type paintStruct struct {
	Hdc         uintptr
	Erase       int32
	RcPaint     w32Rect
	Restore     int32
	IncUpdate   int32
	RgbReserved [32]byte
}

type ocrSession struct {
	vx, vy, vw, vh int32
	brightDC       uintptr
	brightBmp      uintptr
	dimDC          uintptr
	dimBmp         uintptr
	backDC         uintptr
	backBmp        uintptr
	borderBrush    uintptr
	brightPixels   []byte

	hasPrev  bool
	prevRect w32Rect

	dragging  bool
	cancelled bool
	confirmed bool
	startX    int32
	startY    int32
	curX      int32
	curY      int32
}

func (s *ocrSession) selRect() w32Rect {
	x0, x1 := s.startX, s.curX
	if x0 > x1 {
		x0, x1 = x1, x0
	}
	y0, y1 := s.startY, s.curY
	if y0 > y1 {
		y0, y1 = y1, y0
	}
	x0 = max(0, min(x0, s.vw))
	x1 = max(0, min(x1, s.vw))
	y0 = max(0, min(y0, s.vh))
	y1 = max(0, min(y1, s.vh))
	return w32Rect{Left: x0, Top: y0, Right: x1, Bottom: y1}
}

func inflateRect(r w32Rect, pad, maxW, maxH int32) w32Rect {
	return w32Rect{
		Left:   max(0, r.Left-pad),
		Top:    max(0, r.Top-pad),
		Right:  min(maxW, r.Right+pad),
		Bottom: min(maxH, r.Bottom+pad),
	}
}

func unionRect(a, b w32Rect) w32Rect {
	return w32Rect{
		Left:   min(a.Left, b.Left),
		Top:    min(a.Top, b.Top),
		Right:  max(a.Right, b.Right),
		Bottom: max(a.Bottom, b.Bottom),
	}
}

var (
	ocrSelectMu   sync.Mutex
	activeOCR     *ocrSession
	ocrClassOnce  sync.Once
	ocrWndProcCB  uintptr
	ocrClassReady bool
)

func getXParam(lp uintptr) int32 { return int32(int16(uint16(lp))) }
func getYParam(lp uintptr) int32 { return int32(int16(uint16(lp >> 16))) }

func invalidateSelectionDirty(hwnd uintptr, s *ocrSession) {
	cur := inflateRect(s.selRect(), 2, s.vw, s.vh)
	dirty := cur
	if s.hasPrev {
		dirty = unionRect(inflateRect(s.prevRect, 2, s.vw, s.vh), cur)
	}
	procInvalidateRect.Call(hwnd, uintptr(unsafe.Pointer(&dirty)), 0)
}

func ocrWndProc(hwnd uintptr, msg uint32, wp, lp uintptr) uintptr {
	s := activeOCR
	if s == nil {
		r, _, _ := procDefWindowProcW.Call(hwnd, uintptr(msg), wp, lp)
		return r
	}
	switch msg {
	case wmEraseBkgnd:
		return 1
	case wmKeyDown:
		if wp == vkEscape {
			s.cancelled = true
			procDestroyWindow.Call(hwnd)
			return 0
		}
	case wmRButtonUp:
		s.cancelled = true
		procDestroyWindow.Call(hwnd)
		return 0
	case wmLButtonDown:
		s.dragging = true
		s.startX = getXParam(lp)
		s.startY = getYParam(lp)
		s.curX, s.curY = s.startX, s.startY
		procSetCapture.Call(hwnd)
		invalidateSelectionDirty(hwnd, s)
		return 0
	case wmMouseMove:
		if s.dragging {
			s.curX = getXParam(lp)
			s.curY = getYParam(lp)
			invalidateSelectionDirty(hwnd, s)
			return 0
		}
	case wmLButtonUpOC:
		if s.dragging {
			s.dragging = false
			procReleaseCapture.Call()
			s.curX = getXParam(lp)
			s.curY = getYParam(lp)
			r := s.selRect()
			if r.Right-r.Left >= 4 && r.Bottom-r.Top >= 4 {
				s.confirmed = true
			} else {
				s.cancelled = true
			}
			procDestroyWindow.Call(hwnd)
			return 0
		}
	case wmPaint:
		var ps paintStruct
		hdc, _, _ := procBeginPaint.Call(hwnd, uintptr(unsafe.Pointer(&ps)))
		if hdc != 0 {
			if s.hasPrev {
				pr := inflateRect(s.prevRect, 2, s.vw, s.vh)
				pw, ph := pr.Right-pr.Left, pr.Bottom-pr.Top
				if pw > 0 && ph > 0 {
					procBitBlt.Call(s.backDC, uintptr(pr.Left), uintptr(pr.Top), uintptr(pw), uintptr(ph),
						s.dimDC, uintptr(pr.Left), uintptr(pr.Top), srcCopy)
				}
				s.hasPrev = false
			}
			if s.dragging {
				r := s.selRect()
				w, h := r.Right-r.Left, r.Bottom-r.Top
				if w > 0 && h > 0 {
					procBitBlt.Call(s.backDC, uintptr(r.Left), uintptr(r.Top), uintptr(w), uintptr(h),
						s.brightDC, uintptr(r.Left), uintptr(r.Top), srcCopy)
					procFrameRect.Call(s.backDC, uintptr(unsafe.Pointer(&r)), s.borderBrush)
					inner := w32Rect{Left: r.Left + 1, Top: r.Top + 1, Right: r.Right - 1, Bottom: r.Bottom - 1}
					if inner.Right > inner.Left && inner.Bottom > inner.Top {
						procFrameRect.Call(s.backDC, uintptr(unsafe.Pointer(&inner)), s.borderBrush)
					}
					s.prevRect = r
					s.hasPrev = true
				}
			}
			// Blit only the dirty RcPaint region instead of the entire virtual desktop.
			rc := ps.RcPaint
			rw, rh := rc.Right-rc.Left, rc.Bottom-rc.Top
			if rw > 0 && rh > 0 {
				procBitBlt.Call(hdc, uintptr(rc.Left), uintptr(rc.Top), uintptr(rw), uintptr(rh),
					s.backDC, uintptr(rc.Left), uintptr(rc.Top), srcCopy)
			}
			procEndPaint.Call(hwnd, uintptr(unsafe.Pointer(&ps)))
		}
		return 0
	case wmDestroy:
		procPostQuitMessage.Call(0)
		return 0
	}
	r, _, _ := procDefWindowProcW.Call(hwnd, uintptr(msg), wp, lp)
	return r
}

func createTopDownDIB(refDC uintptr, w, h int32) (dc, bmp uintptr, pixels []byte) {
	dc, _, _ = procCreateCompatibleDC.Call(refDC)
	if dc == 0 {
		return 0, 0, nil
	}
	var bi bitmapInfo
	bi.Header = bitmapInfoHeader{
		Size:        uint32(unsafe.Sizeof(bi.Header)),
		Width:       w,
		Height:      -h, // top-down
		Planes:      1,
		BitCount:    32,
		Compression: dibRGB,
	}
	var bits uintptr
	bmp, _, _ = procCreateDIBSection.Call(refDC, uintptr(unsafe.Pointer(&bi)), dibRGB, uintptr(unsafe.Pointer(&bits)), 0, 0)
	if bmp == 0 || bits == 0 {
		procDeleteDC.Call(dc)
		return 0, 0, nil
	}
	procSelectObject.Call(dc, bmp)
	size := int(w) * int(h) * 4
	return dc, bmp, unsafe.Slice((*byte)(nativePtr(bits)), size)
}

// dimBGRABuffer dims src into dst (~58% brightness via (v * 148) >> 8) in parallel.
func dimBGRABuffer(dst, src []byte) {
	n := min(len(dst), len(src)) &^ 3
	if n == 0 {
		return
	}
	dimRange := func(lo, hi int) {
		d := dst[lo:hi]
		s := src[lo:hi]
		for i := 0; i < len(s); i += 4 {
			d[i+0] = uint8((uint32(s[i+0]) * 148) >> 8)
			d[i+1] = uint8((uint32(s[i+1]) * 148) >> 8)
			d[i+2] = uint8((uint32(s[i+2]) * 148) >> 8)
			d[i+3] = 255
		}
	}
	const parallelThreshold = 256 * 1024
	workers := min(runtime.GOMAXPROCS(0), 8)
	if workers <= 1 || n < parallelThreshold {
		dimRange(0, n)
		return
	}
	pixels := n / 4
	chunkPixels := (pixels + workers - 1) / workers
	var wg sync.WaitGroup
	for w := range workers {
		lo := w * chunkPixels * 4
		if lo >= n {
			break
		}
		hi := min((w+1)*chunkPixels*4, n)
		wg.Add(1)
		go func(lo, hi int) {
			defer wg.Done()
			dimRange(lo, hi)
		}(lo, hi)
	}
	wg.Wait()
}

// writeCroppedBMP writes a zero-compression top-down 32-bit BGRA BMP directly
// from the DIB section pixels, avoiding both RGBA swizzling and PNG zlib encoding.
func writeCroppedBMP(w io.Writer, bgra []byte, fullW int, r w32Rect) error {
	width := int(r.Right - r.Left)
	height := int(r.Bottom - r.Top)
	if width <= 0 || height <= 0 {
		return errors.New("empty capture region")
	}
	rowBytes := width * 4
	pixBytes := rowBytes * height
	const headerSize = 54
	var hdr [headerSize]byte
	hdr[0] = 'B'
	hdr[1] = 'M'
	binary.LittleEndian.PutUint32(hdr[2:6], uint32(headerSize+pixBytes))
	binary.LittleEndian.PutUint32(hdr[10:14], headerSize)
	binary.LittleEndian.PutUint32(hdr[14:18], 40) // BITMAPINFOHEADER
	binary.LittleEndian.PutUint32(hdr[18:22], uint32(int32(width)))
	binary.LittleEndian.PutUint32(hdr[22:26], uint32(int32(-height))) // top-down
	binary.LittleEndian.PutUint16(hdr[26:28], 1)                      // planes
	binary.LittleEndian.PutUint16(hdr[28:30], 32)                     // bit count
	binary.LittleEndian.PutUint32(hdr[30:34], 0)                      // BI_RGB
	binary.LittleEndian.PutUint32(hdr[34:38], uint32(pixBytes))
	if _, err := w.Write(hdr[:]); err != nil {
		return err
	}
	for y := range height {
		srcStart := ((int(r.Top)+y)*fullW + int(r.Left)) * 4
		if _, err := w.Write(bgra[srcStart : srcStart+rowBytes]); err != nil {
			return err
		}
	}
	return nil
}

func selectScreenRegionBMP(out io.Writer) (bool, error) {
	ocrSelectMu.Lock()
	defer ocrSelectMu.Unlock()

	vxR, _, _ := procGetSystemMetrics.Call(smXVirtualScreen)
	vyR, _, _ := procGetSystemMetrics.Call(smYVirtualScreen)
	vwR, _, _ := procGetSystemMetrics.Call(smCxVirtualScreen)
	vhR, _, _ := procGetSystemMetrics.Call(smCyVirtualScreen)
	vx, vy, vw, vh := int32(vxR), int32(vyR), int32(vwR), int32(vhR)
	if vw <= 0 || vh <= 0 {
		return false, errors.New("couldn't read screen dimensions")
	}

	screenDC, _, _ := procGetDC.Call(0)
	if screenDC == 0 {
		return false, errors.New("couldn't acquire screen device context")
	}
	defer procReleaseDC.Call(0, screenDC)

	brightDC, brightBmp, brightPix := createTopDownDIB(screenDC, vw, vh)
	if brightDC == 0 {
		return false, errors.New("couldn't capture screen")
	}
	defer procDeleteDC.Call(brightDC)
	defer procDeleteObject.Call(brightBmp)

	dimDC, dimBmp, dimPix := createTopDownDIB(screenDC, vw, vh)
	if dimDC == 0 {
		return false, errors.New("couldn't prepare screen overlay")
	}
	defer procDeleteDC.Call(dimDC)
	defer procDeleteObject.Call(dimBmp)

	backDC, backBmp, _ := createTopDownDIB(screenDC, vw, vh)
	if backDC == 0 {
		return false, errors.New("couldn't prepare screen buffer")
	}
	defer procDeleteDC.Call(backDC)
	defer procDeleteObject.Call(backBmp)

	procBitBlt.Call(brightDC, 0, 0, uintptr(vw), uintptr(vh), screenDC, uintptr(vx), uintptr(vy), srcCopy|captureBlt)
	dimBGRABuffer(dimPix, brightPix)
	// Initialize backDC once with the dimmed screen; WM_PAINT only restores/blits dirty rects.
	procBitBlt.Call(backDC, 0, 0, uintptr(vw), uintptr(vh), dimDC, 0, 0, srcCopy)

	borderBrush, _, _ := procCreateSolidBrush.Call(0x00FFFFFF)
	if borderBrush != 0 {
		defer procDeleteObject.Call(borderBrush)
	}

	// brightDC/brightBmp stay alive via defer until after selectScreenRegionBMP returns.
	sess := &ocrSession{
		vx: vx, vy: vy, vw: vw, vh: vh,
		brightDC: brightDC, brightBmp: brightBmp,
		dimDC: dimDC, dimBmp: dimBmp,
		backDC: backDC, backBmp: backBmp,
		borderBrush:  borderBrush,
		brightPixels: brightPix,
	}

	var confirmed bool
	var uiErr error

	done := make(chan struct{})
	go func() {
		runtime.LockOSThread()
		defer runtime.UnlockOSThread()
		defer close(done)

		hInst, _, _ := procGetModuleHandleW.Call(0)
		className := u16Ptr("KotoOCROverlay")
		ocrClassOnce.Do(func() {
			ocrWndProcCB = syscall.NewCallback(ocrWndProc)
			cursor, _, _ := procLoadCursorW.Call(0, idcCross)
			wc := wndClassExW{
				Size:      uint32(unsafe.Sizeof(wndClassExW{})),
				WndProc:   ocrWndProcCB,
				Instance:  hInst,
				Cursor:    cursor,
				ClassName: className,
			}
			atom, _, _ := procRegisterClassExW.Call(uintptr(unsafe.Pointer(&wc)))
			ocrClassReady = atom != 0
		})
		if !ocrClassReady {
			uiErr = errors.New("couldn't register screen capture overlay")
			return
		}

		activeOCR = sess
		defer func() { activeOCR = nil }()

		hwnd, _, _ := procCreateWindowExW.Call(
			wsExTopmost|wsExToolWindow,
			uintptr(unsafe.Pointer(className)),
			uintptr(unsafe.Pointer(u16Ptr("Koto Scan Screen"))),
			wsPopup|wsVisible,
			uintptr(vx), uintptr(vy), uintptr(vw), uintptr(vh),
			0, 0, hInst, 0,
		)
		if hwnd == 0 {
			uiErr = errors.New("couldn't create screen capture overlay")
			return
		}
		procShowWindow.Call(hwnd, swShowNormal)
		procUpdateWindow.Call(hwnd)

		var m w32Msg
		for {
			r, _, _ := procGetMessageW.Call(uintptr(unsafe.Pointer(&m)), 0, 0, 0)
			if int32(r) <= 0 {
				break
			}
			procTranslateMessage.Call(uintptr(unsafe.Pointer(&m)))
			procDispatchMessageW.Call(uintptr(unsafe.Pointer(&m)))
		}
		if sess.confirmed && !sess.cancelled {
			if err := writeCroppedBMP(out, sess.brightPixels, int(sess.vw), sess.selRect()); err != nil {
				uiErr = err
				return
			}
			confirmed = true
		}
	}()
	<-done
	return confirmed, uiErr
}

const ocrWorkerPowerShellScript = `
[Console]::InputEncoding = [System.Text.Encoding]::UTF8
[Console]::OutputEncoding = [System.Text.Encoding]::UTF8
Add-Type -AssemblyName System.Runtime.WindowsRuntime
$asTask = [System.WindowsRuntimeSystemExtensions].GetMethods() |
  Where-Object { $_.Name -eq 'AsTask' -and $_.GetParameters().Count -eq 1 -and $_.GetParameters()[0].ParameterType.Name -eq 'IAsyncOperation` + "`1" + `' } |
  Select-Object -First 1
function Await-WinRT($op, $resultType) {
  $task = $asTask.MakeGenericMethod($resultType).Invoke($null, @($op))
  $task.GetAwaiter().GetResult()
}

[void][Windows.Storage.StorageFile, Windows.Storage, ContentType=WindowsRuntime]
[void][Windows.Graphics.Imaging.BitmapDecoder, Windows.Graphics.Imaging, ContentType=WindowsRuntime]
[void][Windows.Graphics.Imaging.SoftwareBitmap, Windows.Graphics.Imaging, ContentType=WindowsRuntime]
[void][Windows.Media.Ocr.OcrEngine, Windows.Foundation, ContentType=WindowsRuntime]
[void][Windows.Media.Ocr.OcrResult, Windows.Foundation, ContentType=WindowsRuntime]
[void][Windows.Globalization.Language, Windows.Globalization, ContentType=WindowsRuntime]

$engineCache = @{}
function Get-Engine($la, $lb) {
  $key = "$la|$lb"
  if ($engineCache.ContainsKey($key)) { return $engineCache[$key] }
  $engine = $null
  foreach ($code in @($la, $lb)) {
    if ([string]::IsNullOrWhiteSpace($code)) { continue }
    try {
      $lang = [Windows.Globalization.Language]::new($code)
      if ([Windows.Media.Ocr.OcrEngine]::IsLanguageSupported($lang)) {
        $engine = [Windows.Media.Ocr.OcrEngine]::TryCreateFromLanguage($lang)
        if ($engine -ne $null) { break }
      }
    } catch {}
  }
  if ($engine -eq $null) {
    $engine = [Windows.Media.Ocr.OcrEngine]::TryCreateFromUserProfileLanguages()
  }
  if ($engine -ne $null) { $engineCache[$key] = $engine }
  return $engine
}

[Console]::Out.WriteLine("READY")
[Console]::Out.Flush()

while ($null -ne ($line = [Console]::In.ReadLine())) {
  if ($line -eq "QUIT") { break }
  try {
    $parts = $line -split "` + "`t" + `", 3
    if ($parts.Length -lt 3) { throw "Invalid OCR request." }
    $engine = Get-Engine $parts[0] $parts[1]
    if ($engine -eq $null) { throw "Windows OCR language pack unavailable." }
    $file = Await-WinRT ([Windows.Storage.StorageFile]::GetFileFromPathAsync($parts[2])) ([Windows.Storage.StorageFile])
    $stream = Await-WinRT ($file.OpenReadAsync()) ([Windows.Storage.Streams.IRandomAccessStreamWithContentType])
    try {
      $decoder = Await-WinRT ([Windows.Graphics.Imaging.BitmapDecoder]::CreateAsync($stream)) ([Windows.Graphics.Imaging.BitmapDecoder])
      $bitmap = Await-WinRT ($decoder.GetSoftwareBitmapAsync()) ([Windows.Graphics.Imaging.SoftwareBitmap])
      $res = Await-WinRT ($engine.RecognizeAsync($bitmap)) ([Windows.Media.Ocr.OcrResult])
      $lines = New-Object System.Collections.Generic.List[string]
      foreach ($l in $res.Lines) { $lines.Add($l.Text) }
      $joined = [string]::Join("` + "`n" + `", $lines)
      $b64 = [Convert]::ToBase64String([System.Text.Encoding]::UTF8.GetBytes($joined))
      [Console]::Out.WriteLine("OK:" + $b64)
    } finally {
      if ($stream -ne $null) { $stream.Dispose() }
    }
  } catch {
    $msg = $_.Exception.Message
    if ([string]::IsNullOrWhiteSpace($msg)) { $msg = "couldn't read text from the screen" }
    $b64 = [Convert]::ToBase64String([System.Text.Encoding]::UTF8.GetBytes($msg))
    [Console]::Out.WriteLine("ERR:" + $b64)
  }
  [Console]::Out.Flush()
}
`

type ocrWorker struct {
	cmd       *exec.Cmd
	stdin     io.WriteCloser
	stdout    *bufio.Reader
	idleTimer *time.Timer
}

var (
	ocrWorkerMu     sync.Mutex
	activeOCRWorker *ocrWorker
)

func startOCRWorkerLocked() (*ocrWorker, error) {
	if activeOCRWorker != nil {
		return activeOCRWorker, nil
	}
	cmd := exec.Command("powershell.exe", "-NoProfile", "-NonInteractive", "-ExecutionPolicy", "Bypass", "-Command", ocrWorkerPowerShellScript)
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true}
	stdin, err := cmd.StdinPipe()
	if err != nil {
		return nil, err
	}
	stdoutPipe, err := cmd.StdoutPipe()
	if err != nil {
		_ = stdin.Close()
		return nil, err
	}
	if err := cmd.Start(); err != nil {
		_ = stdin.Close()
		_ = stdoutPipe.Close()
		return nil, err
	}
	br := bufio.NewReader(stdoutPipe)
	ready, err := br.ReadString('\n')
	if err != nil || strings.TrimSpace(ready) != "READY" {
		_ = stdin.Close()
		_ = cmd.Process.Kill()
		_ = cmd.Wait()
		return nil, errors.New("couldn't start Windows OCR worker")
	}
	w := &ocrWorker{cmd: cmd, stdin: stdin, stdout: br}
	w.idleTimer = time.AfterFunc(ocrWorkerIdleTimeout, func() {
		stopSpecificOCRWorker(w)
	})
	activeOCRWorker = w
	return w, nil
}

func stopSpecificOCRWorker(w *ocrWorker) {
	ocrWorkerMu.Lock()
	if activeOCRWorker != w {
		ocrWorkerMu.Unlock()
		return
	}
	activeOCRWorker = nil
	ocrWorkerMu.Unlock()
	w.close()
}

func stopOCRWorker() {
	ocrWorkerMu.Lock()
	w := activeOCRWorker
	activeOCRWorker = nil
	ocrWorkerMu.Unlock()
	if w != nil {
		w.close()
	}
}

func (w *ocrWorker) close() {
	if w.idleTimer != nil {
		w.idleTimer.Stop()
	}
	_, _ = io.WriteString(w.stdin, "QUIT\n")
	_ = w.stdin.Close()
	if w.cmd != nil && w.cmd.Process != nil {
		_ = w.cmd.Process.Kill()
		_ = w.cmd.Wait()
	}
}

func warmOCRWorkerAsync() {
	go func() {
		ocrWorkerMu.Lock()
		defer ocrWorkerMu.Unlock()
		_, _ = startOCRWorkerLocked()
	}()
}

func runOCRWithWorker(tmpPath, localeA, localeB string) (string, error) {
	la := strings.ReplaceAll(strings.TrimSpace(localeA), "\t", " ")
	lb := strings.ReplaceAll(strings.TrimSpace(localeB), "\t", " ")
	for attempt := range 2 {
		ocrWorkerMu.Lock()
		w, err := startOCRWorkerLocked()
		if err != nil {
			ocrWorkerMu.Unlock()
			return "", err
		}
		if w.idleTimer != nil {
			w.idleTimer.Reset(ocrWorkerIdleTimeout)
		}
		_, writeErr := io.WriteString(w.stdin, la+"\t"+lb+"\t"+tmpPath+"\n")
		var resp string
		var readErr error
		if writeErr == nil {
			resp, readErr = w.stdout.ReadString('\n')
		}
		if writeErr != nil || readErr != nil {
			activeOCRWorker = nil
			ocrWorkerMu.Unlock()
			w.close()
			if attempt == 0 {
				continue
			}
			return "", errors.New("couldn't read text from the screen")
		}
		ocrWorkerMu.Unlock()

		resp = strings.TrimSpace(resp)
		if b64, ok := strings.CutPrefix(resp, "OK:"); ok {
			raw, err := base64.StdEncoding.DecodeString(b64)
			if err != nil {
				return "", errors.New("couldn't read text from the screen")
			}
			return strings.TrimSpace(strings.ReplaceAll(string(raw), "\r\n", "\n")), nil
		}
		if b64, ok := strings.CutPrefix(resp, "ERR:"); ok {
			raw, err := base64.StdEncoding.DecodeString(b64)
			if err == nil && len(raw) > 0 {
				return "", errors.New(strings.TrimSpace(string(raw)))
			}
			return "", errors.New("couldn't read text from the screen")
		}
		return "", errors.New("couldn't read text from the screen")
	}
	return "", errors.New("couldn't read text from the screen")
}

func (b *windowsBridge) ScanScreenOCR(localeA, localeB string) (string, error) {
	// Pre-warm PowerShell + WinRT while the user aims and drags the capture box.
	warmOCRWorkerAsync()

	tmpFile, err := os.CreateTemp("", "koto-scan-*.bmp")
	if err != nil {
		return "", err
	}
	tmpPath := tmpFile.Name()
	defer func() { _ = os.Remove(tmpPath) }()

	ok, err := selectScreenRegionBMP(tmpFile)
	closeErr := tmpFile.Close()
	if err != nil {
		return "", err
	}
	if closeErr != nil {
		return "", closeErr
	}
	if !ok {
		return "", nil // cancelled by user
	}

	text, err := runOCRWithWorker(tmpPath, localeA, localeB)
	if err != nil {
		return "", err
	}
	if text == "" {
		return "", errors.New("no text found in that area")
	}
	return text, nil
}
