package main

import (
	"context"
	"os"
	"path/filepath"
	"testing"
)

// An invalid scene stops the run before Chrome starts. The fail report of an earlier run
// must be gone anyway, so that it does not explain the wrong failure.
func TestInvalidSceneRemovesOldFailReport(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("REEL_CONFIG_PATH", filepath.Join(dir, "config.yaml"))
	out := filepath.Join(dir, "out")
	oldReport := filepath.Join(out, "fail", "report.md")
	scenePath := filepath.Join(dir, "scene.yaml")
	if err := os.WriteFile(scenePath, []byte("beats: []\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	for _, cmd := range []func(context.Context, []string) error{runPreview, runRecord} {
		if err := os.MkdirAll(filepath.Dir(oldReport), 0o750); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(oldReport, []byte("old"), 0o600); err != nil {
			t.Fatal(err)
		}
		if err := cmd(context.Background(), []string{"--out", out, scenePath}); err == nil {
			t.Fatal("expected the invalid scene to fail")
		}
		if _, err := os.Stat(oldReport); !os.IsNotExist(err) {
			t.Fatalf("old fail report still exists: %v", err)
		}
	}
}
