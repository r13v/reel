package main

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"time"
)

const (
	defaultReleaseBaseURL = "https://github.com/r13v/reel/releases/latest/download"
	maxInstallerBytes     = 1 << 20
)

type installKind int

const (
	installScript installKind = iota
	installBrewCask
	installBrewFormula
)

type installTarget struct {
	kind installKind
	dir  string
}

type cmdRunner func(ctx context.Context, name string, args, extraEnv []string, stdin io.Reader, stdout, stderr io.Writer) error

func execCmd(ctx context.Context, name string, args, extraEnv []string, stdin io.Reader, stdout, stderr io.Writer) error {
	cmd := exec.CommandContext(ctx, name, args...)
	cmd.Stdin = stdin
	cmd.Stdout = stdout
	cmd.Stderr = stderr
	if len(extraEnv) > 0 {
		cmd.Env = append(os.Environ(), extraEnv...)
	}
	return cmd.Run()
}

func detectInstallMethod(executable string) (installTarget, error) {
	resolved, err := filepath.EvalSymlinks(executable)
	if err != nil {
		return installTarget{}, fmt.Errorf("resolve executable path: %w", err)
	}
	parts := strings.Split(filepath.ToSlash(resolved), "/")
	if slices.Contains(parts, "Caskroom") {
		return installTarget{kind: installBrewCask}, nil
	}
	if slices.Contains(parts, "Cellar") {
		return installTarget{kind: installBrewFormula}, nil
	}
	return installTarget{kind: installScript, dir: filepath.Dir(resolved)}, nil
}

func runUpdate(ctx context.Context, executable, releaseBaseURL string, runner cmdRunner, stdin io.Reader, stdout, stderr io.Writer) error {
	target, err := detectInstallMethod(executable)
	if err != nil {
		return err
	}

	switch target.kind {
	case installBrewCask:
		return runner(ctx, "brew", []string{"upgrade", "--cask", "r13v/apps/reel"}, nil, stdin, stdout, stderr)
	case installBrewFormula:
		return runner(ctx, "brew", []string{"upgrade", "r13v/apps/reel"}, nil, stdin, stdout, stderr)
	case installScript:
		return runScriptUpdate(ctx, target.dir, releaseBaseURL, runner, stdin, stdout, stderr)
	default:
		return fmt.Errorf("unsupported install method: %d", target.kind)
	}
}

func runScriptUpdate(ctx context.Context, installDir, releaseBaseURL string, runner cmdRunner, stdin io.Reader, stdout, stderr io.Writer) error {
	base := defaultReleaseBaseURL
	if releaseBaseURL != "" {
		base = strings.TrimRight(releaseBaseURL, "/")
	}

	scriptBody, err := fetchInstallerScript(ctx, base+"/install.sh")
	if err != nil {
		return err
	}

	tmpDir, err := os.MkdirTemp("", "reel-update-*")
	if err != nil {
		return fmt.Errorf("create update temp dir: %w", err)
	}
	defer os.RemoveAll(tmpDir)

	scriptPath := filepath.Join(tmpDir, "install.sh")
	if err := os.WriteFile(scriptPath, scriptBody, 0o600); err != nil {
		return fmt.Errorf("write installer script: %w", err)
	}

	extraEnv := []string{"REEL_INSTALL_DIR=" + installDir}
	if base != defaultReleaseBaseURL {
		extraEnv = append(extraEnv, "REEL_RELEASE_BASE_URL="+base)
	}
	return runner(ctx, "sh", []string{scriptPath}, extraEnv, stdin, stdout, stderr)
}

func fetchInstallerScript(ctx context.Context, rawURL string) ([]byte, error) {
	parsed, err := url.Parse(rawURL)
	if err != nil || (parsed.Scheme != "https" && parsed.Scheme != "http") || parsed.Host == "" {
		return nil, fmt.Errorf("invalid installer URL %q", rawURL)
	}
	//nolint:gosec // G704: installer URL is the fixed GitHub release endpoint or an explicit REEL_RELEASE_BASE_URL override
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, parsed.String(), nil)
	if err != nil {
		return nil, fmt.Errorf("build installer request: %w", err)
	}
	client := &http.Client{Timeout: 60 * time.Second}
	//nolint:gosec // G704: installer URL is validated above and intentionally configurable via REEL_RELEASE_BASE_URL
	resp, err := client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("download latest installer: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("download latest installer: HTTP %d", resp.StatusCode)
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxInstallerBytes+1))
	if err != nil {
		return nil, fmt.Errorf("read latest installer: %w", err)
	}
	if len(body) > maxInstallerBytes {
		return nil, fmt.Errorf("downloaded installer script exceeds %d bytes", maxInstallerBytes)
	}
	if len(body) == 0 {
		return nil, fmt.Errorf("downloaded installer script is empty")
	}
	return body, nil
}
