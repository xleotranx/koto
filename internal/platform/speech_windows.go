//go:build windows

package platform

import (
	"os"
	"os/exec"
	"strings"
	"sync"
	"syscall"
)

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
	speechMu.Lock()
	cmd := speechCmd
	speechCmd = nil
	speechMu.Unlock()
	if cmd != nil && cmd.Process != nil {
		_ = cmd.Process.Kill()
	}
}
