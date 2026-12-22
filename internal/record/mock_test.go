package record

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestMissingMockFileFailsBeforeChrome(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("REEL_CONFIG_PATH", filepath.Join(dir, "config.yaml"))
	path := filepath.Join(dir, "scene.yaml")
	raw := "url: http://localhost:3000\nbeats: [{do: [{mock: {url: /a, file: missing.json}}]}]\n"
	if err := os.WriteFile(path, []byte(raw), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := prepare(path, Options{OutDir: dir}); err == nil || !strings.Contains(err.Error(), "missing.json") {
		t.Fatalf("got %v", err)
	}
}
