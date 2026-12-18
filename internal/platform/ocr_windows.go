//go:build windows

package platform

import (
	"bytes"
	"errors"
	"image"
	"image/png"
	"os"
	"os/exec"
	"runtime"
	"strings"
	"sync"
	"syscall"
	"unsafe"
)

var (
	procGetModuleHandleW  = kernel32.NewProc("GetModuleHandleW")

	procGetDC             = user32.NewProc("GetDC")
	procReleaseDC         = user32.NewProc("ReleaseDC")
	procRegisterClassExW  = user32.NewProc("RegisterClassExW")
	procCreateWindowExW   = user32.NewProc("CreateWindowExW")
	procDestroyWindow     = user32.NewProc("DestroyWindow")
	procDefWindowProcW    = user32.NewProc("DefWindowProcW")
	procBeginPaint        = user32.NewProc("BeginPaint")
	procEndPaint          = user32.NewProc("EndPaint")
	procInvalidateRect    = user32.NewProc("InvalidateRect")
	procLoadCursorW       = user32.NewProc("LoadCursorW")
	procSetCapture        = user32.NewProc("SetCapture")
	procReleaseCapture    = user32.NewProc("ReleaseCapture")
	procShowWindow        = user32.NewProc("ShowWindow")
	procUpdateWindow      = user32.NewProc("UpdateWindow")
	procPostQuitMessage   = user32.NewProc("PostQuitMessage")
	procFrameRect         = user32.NewProc("FrameRect")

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
	Hdc        uintptr
	Erase      int32
	RcPaint    w32Rect
	Restore    int32
	IncUpdate  int32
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

var (
	ocrSelectMu   sync.Mutex
	activeOCR     *ocrSession
	ocrClassOnce  sync.Once
	ocrWndProcCB  uintptr
	ocrClassReady bool
)

func getXParam(lp uintptr) int32 { return int32(int16(uint16(lp))) }
func getYParam(lp uintptr) int32 { return int32(int16(uint16(lp >> 16))) }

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
		procInvalidateRect.Call(hwnd, 0, 0)
		return 0
	case wmMouseMove:
		if s.dragging {
			s.curX = getXParam(lp)
			s.curY = getYParam(lp)
			procInvalidateRect.Call(hwnd, 0, 0)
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
			procBitBlt.Call(s.backDC, 0, 0, uintptr(s.vw), uintptr(s.vh), s.dimDC, 0, 0, srcCopy)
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
				}
			}
			procBitBlt.Call(hdc, 0, 0, uintptr(s.vw), uintptr(s.vh), s.backDC, 0, 0, srcCopy)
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

func cropBGRAToNRGBA(bgra []byte, fullW int, r w32Rect) *image.NRGBA {
	w := int(r.Right - r.Left)
	h := int(r.Bottom - r.Top)
	img := image.NewNRGBA(image.Rect(0, 0, w, h))
	for y := range h {
		srcRow := ((int(r.Top) + y) * fullW + int(r.Left)) * 4
		dstRow := y * img.Stride
		for x := range w {
			si := srcRow + x*4
			di := dstRow + x*4
			img.Pix[di+0] = bgra[si+2] // R
			img.Pix[di+1] = bgra[si+1] // G
			img.Pix[di+2] = bgra[si+0] // B
			img.Pix[di+3] = 255        // A
		}
	}
	return img
}

func selectScreenRegion() (*image.NRGBA, bool, error) {
	ocrSelectMu.Lock()
	defer ocrSelectMu.Unlock()

	vxR, _, _ := procGetSystemMetrics.Call(smXVirtualScreen)
	vyR, _, _ := procGetSystemMetrics.Call(smYVirtualScreen)
	vwR, _, _ := procGetSystemMetrics.Call(smCxVirtualScreen)
	vhR, _, _ := procGetSystemMetrics.Call(smCyVirtualScreen)
	vx, vy, vw, vh := int32(vxR), int32(vyR), int32(vwR), int32(vhR)
	if vw <= 0 || vh <= 0 {
		return nil, false, errors.New("couldn't read screen dimensions")
	}

	screenDC, _, _ := procGetDC.Call(0)
	if screenDC == 0 {
		return nil, false, errors.New("couldn't acquire screen device context")
	}
	defer procReleaseDC.Call(0, screenDC)

	brightDC, brightBmp, brightPix := createTopDownDIB(screenDC, vw, vh)
	if brightDC == 0 {
		return nil, false, errors.New("couldn't capture screen")
	}
	defer procDeleteDC.Call(brightDC)
	defer procDeleteObject.Call(brightBmp)

	dimDC, dimBmp, dimPix := createTopDownDIB(screenDC, vw, vh)
	if dimDC == 0 {
		return nil, false, errors.New("couldn't prepare screen overlay")
	}
	defer procDeleteDC.Call(dimDC)
	defer procDeleteObject.Call(dimBmp)

	backDC, backBmp, _ := createTopDownDIB(screenDC, vw, vh)
	if backDC == 0 {
		return nil, false, errors.New("couldn't prepare screen buffer")
	}
	defer procDeleteDC.Call(backDC)
	defer procDeleteObject.Call(backBmp)

	procBitBlt.Call(brightDC, 0, 0, uintptr(vw), uintptr(vh), screenDC, uintptr(vx), uintptr(vy), srcCopy|captureBlt)
	for i := 0; i < len(brightPix); i += 4 {
		dimPix[i+0] = uint8(int(brightPix[i+0]) * 58 / 100)
		dimPix[i+1] = uint8(int(brightPix[i+1]) * 58 / 100)
		dimPix[i+2] = uint8(int(brightPix[i+2]) * 58 / 100)
		dimPix[i+3] = 255
	}

	// Copy bright pixels to Go-owned memory before releasing/modifying DC.
	captured := make([]byte, len(brightPix))
	copy(captured, brightPix)

	borderBrush, _, _ := procCreateSolidBrush.Call(0x00FFFFFF)
	if borderBrush != 0 {
		defer procDeleteObject.Call(borderBrush)
	}

	sess := &ocrSession{
		vx: vx, vy: vy, vw: vw, vh: vh,
		brightDC: brightDC, brightBmp: brightBmp,
		dimDC: dimDC, dimBmp: dimBmp,
		backDC: backDC, backBmp: backBmp,
		borderBrush:  borderBrush,
		brightPixels: captured,
	}

	var cropped *image.NRGBA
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
			cropped = cropBGRAToNRGBA(sess.brightPixels, int(sess.vw), sess.selRect())
			confirmed = true
		}
	}()
	<-done
	return cropped, confirmed, uiErr
}

const ocrPowerShellScript = `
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

$engine = $null
foreach ($code in @($env:KOTO_OCR_LANG_A, $env:KOTO_OCR_LANG_B)) {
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
if ($engine -eq $null) {
  throw "Windows OCR language pack unavailable."
}

$file = Await-WinRT ([Windows.Storage.StorageFile]::GetFileFromPathAsync($env:KOTO_OCR_PATH)) ([Windows.Storage.StorageFile])
$stream = Await-WinRT ($file.OpenReadAsync()) ([Windows.Storage.Streams.IRandomAccessStreamWithContentType])
try {
  $decoder = Await-WinRT ([Windows.Graphics.Imaging.BitmapDecoder]::CreateAsync($stream)) ([Windows.Graphics.Imaging.BitmapDecoder])
  $bitmap = Await-WinRT ($decoder.GetSoftwareBitmapAsync()) ([Windows.Graphics.Imaging.SoftwareBitmap])
  $res = Await-WinRT ($engine.RecognizeAsync($bitmap)) ([Windows.Media.Ocr.OcrResult])
  foreach ($line in $res.Lines) {
    [Console]::Out.WriteLine($line.Text)
  }
} finally {
  if ($stream -ne $null) { $stream.Dispose() }
}
`

func (b *windowsBridge) ScanScreenOCR(localeA, localeB string) (string, error) {
	img, ok, err := selectScreenRegion()
	if err != nil {
		return "", err
	}
	if !ok || img == nil {
		return "", nil // cancelled by user
	}

	tmpFile, err := os.CreateTemp("", "koto-scan-*.png")
	if err != nil {
		return "", err
	}
	tmpPath := tmpFile.Name()
	defer func() { _ = os.Remove(tmpPath) }()

	if err := png.Encode(tmpFile, img); err != nil {
		_ = tmpFile.Close()
		return "", err
	}
	if err := tmpFile.Close(); err != nil {
		return "", err
	}

	cmd := exec.Command("powershell.exe", "-NoProfile", "-NonInteractive", "-ExecutionPolicy", "Bypass", "-Command", "-")
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true}
	cmd.Stdin = strings.NewReader(ocrPowerShellScript)
	cmd.Env = append(os.Environ(),
		"KOTO_OCR_PATH="+tmpPath,
		"KOTO_OCR_LANG_A="+strings.TrimSpace(localeA),
		"KOTO_OCR_LANG_B="+strings.TrimSpace(localeB),
	)
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		if msg := strings.TrimSpace(stderr.String()); msg != "" {
			return "", errors.New(msg)
		}
		return "", errors.New("couldn't read text from the screen")
	}
	text := strings.TrimSpace(strings.ReplaceAll(stdout.String(), "\r\n", "\n"))
	if text == "" {
		return "", errors.New("no text found in that area")
	}
	return text, nil
}
