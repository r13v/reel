package record

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestBadMockFileFailsBeforeChrome(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("REEL_CONFIG_PATH", filepath.Join(dir, "config.yaml"))
	if err := os.WriteFile(filepath.Join(dir, "chat.sse"), []byte(": delay 400\ndata: a\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "scene.yaml")
	for rule, want := range map[string]string{
		"file: missing.json":          "missing.json",
		"file: chat.sse, every: 60ms": "chat.sse: invalid delay line",
	} {
		raw := "url: http://localhost:3000\nbeats: [{do: [{mock: {url: /a, " + rule + "}}]}]\n"
		if err := os.WriteFile(path, []byte(raw), 0o600); err != nil {
			t.Fatal(err)
		}
		if _, err := prepare(context.Background(), path, Options{OutDir: dir}); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: got %v, want %q", rule, err, want)
		}
	}
}
