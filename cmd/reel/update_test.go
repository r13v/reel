package main

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"testing"
)

func TestVersionCommands(t *testing.T) {
	orig := version
	version = "1.2.3"
	defer func() { version = orig }()

	for _, args := range [][]string{{"--version"}, {"version"}} {
		var out bytes.Buffer
		if err := run(args, &out); err != nil {
			t.Fatalf("run(%v) failed: %v", args, err)
		}
		if out.String() != "1.2.3\n" {
			t.Fatalf("run(%v) stdout = %q, want %q", args, out.String(), "1.2.3\n")
		}
	}
	if err := run([]string{"--version", "extra"}, io.Discard); err == nil {
		t.Fatal("expected error for extra arg on --version")
	}
	if err := run([]string{"update", "extra"}, io.Discard); err == nil {
		t.Fatal("expected error for extra arg on update")
	}
}

func TestDetectInstallMethod(t *testing.T) {
	root := t.TempDir()

	makeFile := func(rel string) string {
		t.Helper()
		p := filepath.Join(root, rel)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte("bin"), 0o755); err != nil {
			t.Fatal(err)
		}
		return p
	}

	caskBin := makeFile("opt/homebrew/Caskroom/reel/0.1.0/reel")
	cellarBin := makeFile("opt/homebrew/Cellar/reel/0.1.0/bin/reel")
	localBin := makeFile("Users/demo/.local/bin/reel")

	caskLink := filepath.Join(root, "opt/homebrew/bin/reel")
	if err := os.MkdirAll(filepath.Dir(caskLink), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(caskBin, caskLink); err != nil {
		t.Fatal(err)
	}

	localLink := filepath.Join(root, "usr/local/bin/reel")
	if err := os.MkdirAll(filepath.Dir(localLink), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(localBin, localLink); err != nil {
		t.Fatal(err)
	}

	resolvedLocalDir, err := filepath.EvalSymlinks(filepath.Dir(localBin))
	if err != nil {
		t.Fatal(err)
	}

	cases := []struct {
		name     string
		path     string
		wantKind installKind
		wantDir  string
	}{
		{"caskroom", caskBin, installBrewCask, ""},
		{"symlink to caskroom", caskLink, installBrewCask, ""},
		{"cellar", cellarBin, installBrewFormula, ""},
		{"local bin", localBin, installScript, resolvedLocalDir},
		{"symlink to local bin", localLink, installScript, resolvedLocalDir},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, err := detectInstallMethod(tc.path)
			if err != nil {
				t.Fatalf("detectInstallMethod(%s) failed: %v", tc.path, err)
			}
			if got.kind != tc.wantKind || got.dir != tc.wantDir {
				t.Fatalf("got %+v, want kind=%v dir=%q", got, tc.wantKind, tc.wantDir)
			}
		})
	}
}

func TestRunUpdate(t *testing.T) {
	root := t.TempDir()
	makeFile := func(rel string) string {
		t.Helper()
		p := filepath.Join(root, rel)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte("bin"), 0o755); err != nil {
			t.Fatal(err)
		}
		return p
	}

	caskBin := makeFile("Caskroom/reel/0.1.0/reel")
	cellarBin := makeFile("Cellar/reel/0.1.0/bin/reel")
	localBin := makeFile("local/bin/reel")

	type call struct {
		name string
		args []string
		env  []string
	}
	var got call
	stubRunner := func(_ context.Context, name string, args, extraEnv []string, _ io.Reader, _, _ io.Writer) error {
		got = call{name: name, args: args, env: extraEnv}
		return nil
	}

	if err := runUpdate(context.Background(), caskBin, "", stubRunner, nil, io.Discard, io.Discard); err != nil {
		t.Fatalf("cask update failed: %v", err)
	}
	if got.name != "brew" || !slices.Equal(got.args, []string{"upgrade", "--cask", "r13v/apps/reel"}) {
		t.Fatalf("unexpected cask command: %+v", got)
	}

	if err := runUpdate(context.Background(), cellarBin, "", stubRunner, nil, io.Discard, io.Discard); err != nil {
		t.Fatalf("formula update failed: %v", err)
	}
	if got.name != "brew" || !slices.Equal(got.args, []string{"upgrade", "r13v/apps/reel"}) {
		t.Fatalf("unexpected formula command: %+v", got)
	}

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/install.sh" {
			_, _ = w.Write([]byte("#!/bin/sh\necho ok\n"))
			return
		}
		http.NotFound(w, r)
	}))
	defer srv.Close()

	if err := runUpdate(context.Background(), localBin, srv.URL, stubRunner, nil, io.Discard, io.Discard); err != nil {
		t.Fatalf("script update failed: %v", err)
	}
	resolvedDir, _ := filepath.EvalSymlinks(filepath.Dir(localBin))
	if got.name != "sh" || len(got.args) != 1 || !slices.Contains(got.env, "REEL_INSTALL_DIR="+resolvedDir) {
		t.Fatalf("unexpected script update invocation: %+v", got)
	}

	badSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		http.Error(w, "boom", http.StatusInternalServerError)
	}))
	defer badSrv.Close()
	if err := runUpdate(context.Background(), localBin, badSrv.URL, stubRunner, nil, io.Discard, io.Discard); err == nil {
		t.Fatal("expected HTTP 500 error from installer download")
	}

	if err := runUpdate(context.Background(), localBin, "/", stubRunner, nil, io.Discard, io.Discard); err == nil || !strings.Contains(err.Error(), "invalid installer URL") {
		t.Fatalf("expected invalid installer URL for '/', got %v", err)
	}

	hugeSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write(bytes.Repeat([]byte("a"), maxInstallerBytes+1))
	}))
	defer hugeSrv.Close()
	if err := runUpdate(context.Background(), localBin, hugeSrv.URL, stubRunner, nil, io.Discard, io.Discard); err == nil || !strings.Contains(err.Error(), "exceeds") {
		t.Fatalf("expected oversized installer error, got %v", err)
	}
}

func makeTarGz(t *testing.T, files map[string][]byte) []byte {
	t.Helper()
	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gz)
	for name, content := range files {
		hdr := &tar.Header{
			Name: name,
			Mode: 0o755,
			Size: int64(len(content)),
		}
		if err := tw.WriteHeader(hdr); err != nil {
			t.Fatal(err)
		}
		if _, err := tw.Write(content); err != nil {
			t.Fatal(err)
		}
	}
	if err := tw.Close(); err != nil {
		t.Fatal(err)
	}
	if err := gz.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func TestInstallScriptEndToEnd(t *testing.T) {
	scriptPath, err := filepath.Abs(filepath.Join("..", "..", "scripts", "install.sh"))
	if err != nil {
		t.Fatal(err)
	}

	var (
		mu           sync.Mutex
		archiveBytes []byte
		checksumLine string
	)

	archiveName := fmt.Sprintf("reel_%s_%s.tar.gz", runtime.GOOS, runtime.GOARCH)

	setRelease := func(ver string, corruptChecksum bool) {
		bin := fmt.Sprintf("#!/bin/sh\necho %s\n", ver)
		tarball := makeTarGz(t, map[string][]byte{"reel": []byte(bin)})
		sum := sha256.Sum256(tarball)
		hexSum := hex.EncodeToString(sum[:])
		if corruptChecksum {
			hexSum = strings.Repeat("0", 64)
		}
		mu.Lock()
		archiveBytes = tarball
		checksumLine = fmt.Sprintf("%s  %s\n", hexSum, archiveName)
		mu.Unlock()
	}

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		cs := checksumLine
		ab := archiveBytes
		mu.Unlock()
		switch r.URL.Path {
		case "/checksums.txt":
			_, _ = w.Write([]byte(cs))
		case "/" + archiveName:
			_, _ = w.Write(ab)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	installDir := filepath.Join(t.TempDir(), "bin")
	runInstall := func() ([]byte, error) {
		cmd := exec.Command("/bin/sh", scriptPath)
		cmd.Env = append(os.Environ(),
			"REEL_RELEASE_BASE_URL="+srv.URL,
			"REEL_INSTALL_DIR="+installDir,
		)
		return cmd.CombinedOutput()
	}

	setRelease("v1.0.0", false)
	if out, err := runInstall(); err != nil {
		t.Fatalf("fresh install failed: %v\n%s", err, out)
	}
	installed := filepath.Join(installDir, "reel")
	if out, err := exec.Command(installed).CombinedOutput(); err != nil || strings.TrimSpace(string(out)) != "v1.0.0" {
		t.Fatalf("fresh installed binary output=%q err=%v", string(out), err)
	}

	setRelease("v2.0.0", false)
	if out, err := runInstall(); err != nil {
		t.Fatalf("re-install failed: %v\n%s", err, out)
	}
	if out, err := exec.Command(installed).CombinedOutput(); err != nil || strings.TrimSpace(string(out)) != "v2.0.0" {
		t.Fatalf("re-installed binary output=%q err=%v", string(out), err)
	}

	setRelease("v3.0.0", true)
	if out, err := runInstall(); err == nil || !strings.Contains(string(out), "checksum mismatch") {
		t.Fatalf("expected checksum mismatch failure, got err=%v out=%s", err, out)
	}
	if out, err := exec.Command(installed).CombinedOutput(); err != nil || strings.TrimSpace(string(out)) != "v2.0.0" {
		t.Fatalf("failed install corrupted existing binary: output=%q err=%v", string(out), err)
	}
}
