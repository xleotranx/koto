//go:build windows

package platform

import (
	"os"
	"os/exec"
	"runtime"
	"strings"
	"sync"
	"syscall"
	"unsafe"
)

var (
	procCoInitializeEx   = ole32.NewProc("CoInitializeEx")
	procCoUninitialize   = ole32.NewProc("CoUninitialize")
	procCoCreateInstance = ole32.NewProc("CoCreateInstance")
)

type comGUID struct {
	Data1 uint32
	Data2 uint16
	Data3 uint16
	Data4 [8]byte
}

var (
	clsidSpVoice = comGUID{
		Data1: 0x96749377,
		Data2: 0x3391,
		Data3: 0x11D2,
		Data4: [8]byte{0x9E, 0xE3, 0x00, 0xC0, 0x4F, 0x79, 0x73, 0x96},
	}
	iidISpVoice = comGUID{
		Data1: 0x6C44DF74,
		Data2: 0x72B9,
		Data3: 0x4992,
		Data4: [8]byte{0xA1, 0xEC, 0xEF, 0x99, 0x6E, 0x04, 0x22, 0xD4},
	}
)

const (
	coinitApartmentThreaded = 0x2
	clsctxAll               = 0x17
	sFalse                  = 0x1

	spfAsync            = 1 << 0
	spfPurgeBeforeSpeak = 1 << 1
	spfIsXML            = 1 << 3
	spfIsNotXML         = 1 << 4

	spVoiceVtblRelease = 2
	spVoiceVtblSpeak   = 20
)

type comObj struct {
	vtbl *uintptr
}

func comVtblCall(obj *comObj, idx uintptr, args ...uintptr) uintptr {
	fn := *(*uintptr)(unsafe.Pointer(uintptr(unsafe.Pointer(obj.vtbl)) + idx*unsafe.Sizeof(uintptr(0))))
	switch len(args) {
	case 0:
		r, _, _ := syscall.SyscallN(fn, uintptr(unsafe.Pointer(obj)))
		return r
	default:
		callArgs := make([]uintptr, 1+len(args))
		callArgs[0] = uintptr(unsafe.Pointer(obj))
		copy(callArgs[1:], args)
		r, _, _ := syscall.SyscallN(fn, callArgs...)
		return r
	}
}

type sapiRequest struct {
	text   string
	locale string
	stop   bool
	done   chan bool
}

var (
	sapiMu     sync.Mutex
	sapiReqCh  chan sapiRequest
	sapiFailed bool
)

// localeToLangID maps common BCP-47 locale prefixes to Windows SAPI hex LCIDs.
func localeToLangID(locale string) string {
	norm := strings.ToLower(strings.ReplaceAll(strings.TrimSpace(locale), "_", "-"))
	switch {
	case norm == "":
		return ""
	case strings.HasPrefix(norm, "en-gb"):
		return "809"
	case strings.HasPrefix(norm, "en"):
		return "409"
	case strings.HasPrefix(norm, "vi"):
		return "42a"
	case strings.HasPrefix(norm, "ja"):
		return "411"
	case strings.HasPrefix(norm, "ko"):
		return "412"
	case strings.HasPrefix(norm, "zh-tw"), strings.HasPrefix(norm, "zh-hant"):
		return "404"
	case strings.HasPrefix(norm, "zh"):
		return "804"
	case strings.HasPrefix(norm, "fr"):
		return "40c"
	case strings.HasPrefix(norm, "de"):
		return "407"
	case strings.HasPrefix(norm, "es"):
		return "40a"
	default:
		return ""
	}
}

func escapeXMLText(s string) string {
	r := strings.NewReplacer(
		"&", "&amp;",
		"<", "&lt;",
		">", "&gt;",
	)
	return r.Replace(s)
}

func initSAPIVoice() bool {
	sapiMu.Lock()
	if sapiReqCh != nil {
		sapiMu.Unlock()
		return true
	}
	if sapiFailed {
		sapiMu.Unlock()
		return false
	}
	if !hasProc(procCoInitializeEx) || !hasProc(procCoCreateInstance) {
		sapiFailed = true
		sapiMu.Unlock()
		return false
	}

	reqCh := make(chan sapiRequest, 8)
	ready := make(chan bool, 1)

	go func() {
		runtime.LockOSThread()
		defer runtime.UnlockOSThread()

		hr, _, _ := procCoInitializeEx.Call(0, coinitApartmentThreaded)
		needUninit := hr == 0 || hr == sFalse
		if hr != 0 && hr != sFalse && hr != 0x80010106 { // RPC_E_CHANGED_MODE is fine
			ready <- false
			return
		}
		if needUninit {
			defer procCoUninitialize.Call()
		}

		var voicePtr uintptr
		hr, _, _ = procCoCreateInstance.Call(
			uintptr(unsafe.Pointer(&clsidSpVoice)),
			0,
			clsctxAll,
			uintptr(unsafe.Pointer(&iidISpVoice)),
			uintptr(unsafe.Pointer(&voicePtr)),
		)
		if int32(hr) < 0 || voicePtr == 0 {
			ready <- false
			return
		}
		voice := (*comObj)(nativePtr(voicePtr))
		defer comVtblCall(voice, spVoiceVtblRelease)

		ready <- true
		for req := range reqCh {
			if req.stop {
				hr := comVtblCall(voice, spVoiceVtblSpeak, 0, spfAsync|spfPurgeBeforeSpeak, 0)
				if req.done != nil {
					req.done <- int32(hr) >= 0
				}
				continue
			}
			flags := uintptr(spfAsync | spfPurgeBeforeSpeak | spfIsNotXML)
			speakText := req.text
			if langID := localeToLangID(req.locale); langID != "" {
				flags = spfAsync | spfPurgeBeforeSpeak | spfIsXML
				speakText = `<lang langid="` + langID + `">` + escapeXMLText(req.text) + `</lang>`
			}
			ptr := u16Ptr(speakText)
			hr := comVtblCall(voice, spVoiceVtblSpeak, uintptr(unsafe.Pointer(ptr)), flags, 0)
			if req.done != nil {
				req.done <- int32(hr) >= 0
			}
		}
	}()

	ok := <-ready
	if !ok {
		sapiFailed = true
		sapiMu.Unlock()
		return false
	}
	sapiReqCh = reqCh
	sapiMu.Unlock()
	return true
}

const speechPowerShellScript = `
Add-Type -AssemblyName System.Speech
$text = $env:KOTO_SPEECH_TEXT
if ([string]::IsNullOrWhiteSpace($text)) { exit 0 }
$synth = New-Object System.Speech.Synthesis.SpeechSynthesizer
try {
  $loc = $env:KOTO_SPEECH_LOCALE
  if (-not [string]::IsNullOrWhiteSpace($loc)) {
    $norm = $loc.Replace('_', '-').ToLowerInvariant()
    foreach ($v in $synth.GetInstalledVoices()) {
      if ($v.Enabled -and $v.VoiceInfo.Culture.Name.ToLowerInvariant().StartsWith($norm)) {
        $synth.SelectVoice($v.VoiceInfo.Name)
        break
      }
    }
  }
  $synth.Speak($text)
} finally {
  $synth.Dispose()
}
`

var (
	speechMu  sync.Mutex
	speechCmd *exec.Cmd
)

func (b *windowsBridge) Speak(text, locale string) bool {
	if strings.TrimSpace(text) == "" {
		return false
	}
	// Fast path: direct Windows COM SAPI (~1-2ms instead of spawning PowerShell ~800ms).
	if initSAPIVoice() {
		sapiMu.Lock()
		ch := sapiReqCh
		sapiMu.Unlock()
		if ch != nil {
			done := make(chan bool, 1)
			ch <- sapiRequest{text: text, locale: locale, done: done}
			return <-done
		}
	}
	return b.speakPowerShell(text, locale)
}

func (b *windowsBridge) speakPowerShell(text, locale string) bool {
	b.StopSpeaking()

	cmd := exec.Command("powershell.exe", "-NoProfile", "-NonInteractive", "-ExecutionPolicy", "Bypass", "-Command", "-")
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true}
	cmd.Stdin = strings.NewReader(speechPowerShellScript)
	cmd.Env = append(os.Environ(),
		"KOTO_SPEECH_TEXT="+text,
		"KOTO_SPEECH_LOCALE="+strings.TrimSpace(locale),
	)

	speechMu.Lock()
	if err := cmd.Start(); err != nil {
		speechMu.Unlock()
		return false
	}
	speechCmd = cmd
	speechMu.Unlock()

	go func(c *exec.Cmd) {
		_ = c.Wait()
		speechMu.Lock()
		if speechCmd == c {
			speechCmd = nil
		}
		speechMu.Unlock()
	}(cmd)
	return true
}

func (b *windowsBridge) StopSpeaking() {
	sapiMu.Lock()
	ch := sapiReqCh
	sapiMu.Unlock()
	if ch != nil {
		done := make(chan bool, 1)
		ch <- sapiRequest{stop: true, done: done}
		<-done
	}

	speechMu.Lock()
	cmd := speechCmd
	speechCmd = nil
	speechMu.Unlock()
	if cmd != nil && cmd.Process != nil {
		_ = cmd.Process.Kill()
	}
}
