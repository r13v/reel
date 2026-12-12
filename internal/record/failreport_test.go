package record

import (
	"context"
	"io"
	"os"
	"path/filepath"
	"testing"
)

func TestInvalidSceneRemovesOldFailReport(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("REEL_CONFIG_PATH", filepath.Join(dir, "config.yaml"))
	out := filepath.Join(dir, "out")
	oldReport := filepath.Join(out, "fail", "report.md")
	scenePath := filepath.Join(dir, "scene.yaml")
	if err := os.WriteFile(scenePath, []byte("beats: []\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	record := func(ctx context.Context, path string, opts Options) error {
		_, err := Record(ctx, path, opts)
		return err
	}
	for _, run := range []func(context.Context, string, Options) error{Preview, record} {
		if err := os.MkdirAll(filepath.Dir(oldReport), 0o750); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(oldReport, []byte("old"), 0o600); err != nil {
			t.Fatal(err)
		}
		if err := run(context.Background(), scenePath, Options{OutDir: out, Log: io.Discard}); err == nil {
			t.Fatal("expected the invalid scene to fail")
		}
		if _, err := os.Stat(oldReport); !os.IsNotExist(err) {
			t.Fatalf("old fail report still exists: %v", err)
		}
	}
}
