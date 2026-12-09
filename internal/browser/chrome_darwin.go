//go:build darwin

package browser

import (
	"fmt"
	"os"
	"path/filepath"
)

const defaultDarwinChromePath = "/Applications/Google Chrome.app/Contents/MacOS/Google Chrome"

func defaultChromePath() (string, error) {
	if _, err := os.Stat(defaultDarwinChromePath); err != nil {
		return "", fmt.Errorf("google chrome not found at %s (install Google Chrome %d+ or set REEL_CHROME_PATH): %w",
			defaultDarwinChromePath, MinChromeMajor, err)
	}
	return defaultDarwinChromePath, nil
}

func attachPortFile(home string) string {
	return filepath.Join(home, "Library", "Application Support", "Google", "Chrome", "DevToolsActivePort")
}
