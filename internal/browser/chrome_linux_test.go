//go:build linux

package browser

import (
	"os"
	"path/filepath"
	"testing"
)

func TestDefaultChromePathFindsChromium(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("PATH", dir)
	chromium := filepath.Join(dir, "chromium")
	if err := os.WriteFile(chromium, []byte("#!/bin/sh\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	if got, err := defaultChromePath(); err != nil || got != chromium {
		t.Fatalf("defaultChromePath() = %q, %v; want %q", got, err, chromium)
	}

	chrome := filepath.Join(dir, "google-chrome")
	if err := os.WriteFile(chrome, []byte("#!/bin/sh\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	if got, err := defaultChromePath(); err != nil || got != chrome {
		t.Fatalf("defaultChromePath() with Chrome and Chromium = %q, %v; want Chrome %q", got, err, chrome)
	}
}
