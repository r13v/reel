package record

import (
	"context"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestEmptyDiffFailsBeforeChrome(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("REEL_CONFIG_PATH", filepath.Join(dir, "config.yaml"))
	t.Setenv("REEL_CHROME_PATH", filepath.Join(dir, "no-chrome"))
	write := func(name, body string) string {
		t.Helper()
		p := filepath.Join(dir, name)
		if err := os.WriteFile(p, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
		return p
	}
	write("a.txt", "a\n")
	for _, args := range [][]string{
		{"init", "-q"},
		{"add", "a.txt"},
		{"-c", "user.name=t", "-c", "user.email=t@example.com", "commit", "-qm", "a"},
	} {
		if out, err := exec.Command("git", append([]string{"-C", dir}, args...)...).CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
	path := write("scene.yaml", "beats:\n  - duration: 1s\n    diff: {path: a.txt, base: HEAD, head: HEAD}\n")
	opts := Options{OutDir: filepath.Join(dir, "out"), Log: io.Discard}
	_, recordErr := Record(context.Background(), path, opts)
	for name, err := range map[string]error{"record": recordErr, "preview": Preview(context.Background(), path, opts)} {
		if err == nil || !strings.Contains(err.Error(), "beat[0] diff: a.txt has no differences") {
			t.Errorf("%s: got %v", name, err)
		}
	}
}

func TestRecordRemovesOldReview(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("REEL_CONFIG_PATH", filepath.Join(dir, "config.yaml"))
	t.Setenv("REEL_CHROME_PATH", filepath.Join(dir, "no-chrome"))
	path := filepath.Join(dir, "scene.yaml")
	outDir := filepath.Join(dir, "out[1]")
	reviewDir := filepath.Join(outDir, "review")
	keep := filepath.Join(reviewDir, "notes.md")
	old := []string{filepath.Join(reviewDir, "report.md"), filepath.Join(reviewDir, "sheet.png"), filepath.Join(reviewDir, "beats", "beat_00_mid.png")}
	if err := os.MkdirAll(filepath.Join(reviewDir, "beats"), 0o750); err != nil {
		t.Fatal(err)
	}
	for _, p := range append([]string{keep}, old...) {
		if err := os.WriteFile(p, []byte("old"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(path, []byte("beats:\n  - duration: 1s\n    card: {kind: title, title: Hi}\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := Record(context.Background(), path, Options{OutDir: outDir, Log: io.Discard}); err == nil {
		t.Fatal("expected Record to fail without Chrome")
	}
	for _, p := range old {
		if _, err := os.Stat(p); !os.IsNotExist(err) {
			t.Errorf("%s still exists: %v", p, err)
		}
	}
	if _, err := os.Stat(keep); err != nil {
		t.Errorf("a file that reel did not write is gone: %v", err)
	}
}
