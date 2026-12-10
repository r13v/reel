//go:build linux

package browser

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
)

func defaultChromePath() (string, error) {
	for _, name := range []string{"google-chrome", "google-chrome-stable", "chromium", "chromium-browser"} {
		if p, err := exec.LookPath(name); err == nil {
			return p, nil
		}
	}
	return "", fmt.Errorf("neither Google Chrome nor Chromium found in PATH (install google-chrome or chromium %d+, or set REEL_CHROME_PATH)", MinChromeMajor)
}

func attachPortFile(home string) string {
	if xdg := os.Getenv("XDG_CONFIG_HOME"); xdg != "" {
		return filepath.Join(xdg, "google-chrome", "DevToolsActivePort")
	}
	return filepath.Join(home, ".config", "google-chrome", "DevToolsActivePort")
}
