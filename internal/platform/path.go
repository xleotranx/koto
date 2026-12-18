package platform

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// resolvePath returns the existing local path that text names. The result
// never starts with "-", so no command takes it for an option.
func resolvePath(text string) (string, error) {
	path := strings.TrimSpace(text)
	if path == "~" || strings.HasPrefix(path, "~/") || strings.HasPrefix(path, `~\`) {
		home, err := os.UserHomeDir()
		if err != nil {
			return "", err
		}
		if path == "~" {
			path = home
		} else {
			path = filepath.Join(home, path[2:])
		}
	}
	if !filepath.IsAbs(path) {
		return "", fmt.Errorf("%s is a relative path: select its full path", path)
	}
	if _, err := os.Stat(path); err != nil {
		return "", err
	}
	return path, nil
}
