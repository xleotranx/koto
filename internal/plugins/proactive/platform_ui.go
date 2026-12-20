package proactive

import "runtime"

func triggerShortcutLabel() string {
	if runtime.GOOS == "darwin" {
		return "⌘⇧K"
	}
	return "Ctrl+Shift+K"
}

func historyShortcutTooltip() string {
	if runtime.GOOS == "darwin" {
		return "History (⌘H)"
	}
	return "History (Ctrl+H)"
}

func secretStoreName() string {
	switch runtime.GOOS {
	case "darwin":
		return "macOS Keychain"
	case "windows":
		return "Windows Credential Manager"
	default:
		return "system keychain"
	}
}

func osActionLabel() string {
	return "System Action"
}

func defaultAgentAppName() string {
	switch runtime.GOOS {
	case "darwin":
		return "macOS"
	case "windows":
		return "Windows"
	default:
		return "desktop"
	}
}

func needsOSPermissions() bool {
	return runtime.GOOS == "darwin"
}

func calendarConfirmLabel() string {
	if runtime.GOOS == "windows" {
		return "Open Calendar File"
	}
	return "Add to Calendar"
}
