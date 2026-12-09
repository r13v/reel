package browser

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strconv"
	"strings"
	"syscall"
)

const (
	ChromePath     = "/Applications/Google Chrome.app/Contents/MacOS/Google Chrome"
	MinChromeMajor = 144
	ViewportWidth  = 1920
	ViewportHeight = 1080
)

var chromeVersionRe = regexp.MustCompile(`(\d+)\.(\d+)\.(\d+)\.(\d+)`)

// CheckChrome verifies platform (darwin-arm64) and installed Google Chrome >= 144.
func CheckChrome(ctx context.Context) (string, error) {
	if runtime.GOOS != "darwin" || runtime.GOARCH != "arm64" {
		return "", fmt.Errorf("reel v1 supports darwin/arm64 only (running %s/%s)", runtime.GOOS, runtime.GOARCH)
	}
	if _, err := os.Stat(ChromePath); err != nil {
		return "", fmt.Errorf("google chrome not found at %s (install Google Chrome %d+): %w", ChromePath, MinChromeMajor, err)
	}
	out, err := exec.CommandContext(ctx, ChromePath, "--version").CombinedOutput()
	if err != nil {
		return "", fmt.Errorf("failed to check Chrome version: %w (%s)", err, strings.TrimSpace(string(out)))
	}
	ver := strings.TrimSpace(string(out))
	major, err := parseChromeMajor(ver)
	if err != nil {
		return "", fmt.Errorf("unrecognized Chrome version %q: %w", ver, err)
	}
	if major < MinChromeMajor {
		return "", fmt.Errorf("google chrome %d+ is required (found %s)", MinChromeMajor, ver)
	}
	return ver, nil
}

func parseChromeMajor(versionOutput string) (int, error) {
	m := chromeVersionRe.FindStringSubmatch(versionOutput)
	if len(m) < 2 {
		return 0, errors.New("version number not found")
	}
	return strconv.Atoi(m[1])
}

// DefaultProfileDir returns ~/.reel/chrome.
func DefaultProfileDir() (string, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return "", fmt.Errorf("resolve home directory: %w", err)
	}
	return filepath.Join(home, ".reel", "chrome"), nil
}

// ReadAttachURL reads Chrome's DevToolsActivePort file for --attach mode.
func ReadAttachURL() (string, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return "", fmt.Errorf("resolve home directory: %w", err)
	}
	portFile := filepath.Join(home, "Library", "Application Support", "Google", "Chrome", "DevToolsActivePort")
	return readAttachURLFrom(portFile)
}

func readAttachURLFrom(portFile string) (string, error) {
	raw, err := os.ReadFile(portFile)
	if err != nil {
		return "", fmt.Errorf("cannot read %s: enable remote debugging in Chrome at chrome://inspect/#remote-debugging (%w)", portFile, err)
	}
	lines := strings.Split(strings.TrimSpace(string(raw)), "\n")
	if len(lines) < 2 || strings.TrimSpace(lines[0]) == "" || strings.TrimSpace(lines[1]) == "" {
		return "", fmt.Errorf("malformed DevToolsActivePort file %s", portFile)
	}
	port := strings.TrimSpace(lines[0])
	wsPath := strings.TrimSpace(lines[1])
	return fmt.Sprintf("ws://127.0.0.1:%s%s", port, wsPath), nil
}

// AcquireProfileLock ensures no other Chrome or reel process currently uses profileDir.
func AcquireProfileLock(profileDir string) (func(), error) {
	if err := os.MkdirAll(profileDir, 0o750); err != nil {
		return nil, fmt.Errorf("create profile directory %s: %w", profileDir, err)
	}

	// Check Chrome's SingletonLock symlink (points to "<hostname>-<pid>" on macOS).
	singletonPath := filepath.Join(profileDir, "SingletonLock")
	if target, err := os.Readlink(singletonPath); err == nil {
		if pid, ok := parseSingletonPID(target); ok && processAlive(pid) {
			return nil, fmt.Errorf("chrome profile %s is already in use by PID %d (close that Chrome window first)", profileDir, pid)
		}
	}

	// Also take an exclusive non-blocking flock so concurrent reel invocations fail fast.
	lockPath := filepath.Join(profileDir, ".reel.lock")
	f, err := os.OpenFile(lockPath, os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return nil, fmt.Errorf("open profile lock %s: %w", lockPath, err)
	}
	if err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		_ = f.Close()
		return nil, fmt.Errorf("chrome profile %s is already locked by another reel process", profileDir)
	}

	release := func() {
		_ = syscall.Flock(int(f.Fd()), syscall.LOCK_UN)
		_ = f.Close()
	}
	return release, nil
}

func parseSingletonPID(linkTarget string) (int, bool) {
	idx := strings.LastIndexByte(linkTarget, '-')
	if idx < 0 || idx+1 >= len(linkTarget) {
		return 0, false
	}
	pid, err := strconv.Atoi(linkTarget[idx+1:])
	if err != nil || pid <= 0 {
		return 0, false
	}
	return pid, true
}

func processAlive(pid int) bool {
	err := syscall.Kill(pid, 0)
	return err == nil || errors.Is(err, syscall.EPERM)
}
