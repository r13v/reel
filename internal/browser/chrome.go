package browser

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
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
	MinChromeMajor = 144
	ViewportWidth  = 1920
	ViewportHeight = 1080
)

var chromeVersionRe = regexp.MustCompile(`(\d+)\.(\d+)\.(\d+)\.(\d+)`)

func supportedPlatform(goos, goarch string) bool {
	switch goos {
	case "darwin":
		return goarch == "arm64"
	case "linux":
		return goarch == "amd64" || goarch == "arm64"
	default:
		return false
	}
}

// ChromePath returns the resolved Chrome or Chromium binary path.
func ChromePath() (string, error) {
	return chromePath()
}

// ProfileStatus reports whether profileDir is "ready", "locked", or "not created yet"
// without creating or modifying files.
func ProfileStatus(profileDir string) string {
	info, err := os.Stat(profileDir)
	if err != nil || !info.IsDir() {
		return "not created yet"
	}
	singletonPath := filepath.Join(profileDir, "SingletonLock")
	if target, err := os.Readlink(singletonPath); err == nil {
		if pid, ok := parseSingletonPID(target); ok && processAlive(pid) {
			return "locked"
		}
	}
	lockPath := filepath.Join(profileDir, ".reel.lock")
	f, err := os.OpenFile(lockPath, os.O_RDWR, 0)
	if err == nil {
		flockErr := syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB)
		if flockErr != nil {
			_ = f.Close()
			return "locked"
		}
		_ = syscall.Flock(int(f.Fd()), syscall.LOCK_UN)
		_ = f.Close()
	}
	return "ready"
}

func chromePath() (string, error) {
	if custom := os.Getenv("REEL_CHROME_PATH"); custom != "" {
		//nolint:gosec // G703: REEL_CHROME_PATH is an explicit user-configured Chrome binary path
		if _, err := os.Stat(custom); err != nil {
			return "", fmt.Errorf("REEL_CHROME_PATH %q not accessible: %w", custom, err)
		}
		return custom, nil
	}
	return defaultChromePath()
}

// CheckChrome verifies the platform and installed Chrome or Chromium >= 144.
func CheckChrome(ctx context.Context) (string, error) {
	if !supportedPlatform(runtime.GOOS, runtime.GOARCH) {
		return "", fmt.Errorf("reel supports darwin/arm64, linux/amd64, and linux/arm64 (running %s/%s)", runtime.GOOS, runtime.GOARCH)
	}
	bin, err := chromePath()
	if err != nil {
		return "", err
	}
	out, err := exec.CommandContext(ctx, bin, "--version").CombinedOutput()
	if err != nil {
		return "", fmt.Errorf("failed to check Chrome version: %w (%s)", err, strings.TrimSpace(string(out)))
	}
	ver := strings.TrimSpace(string(out))
	major, err := parseChromeMajor(ver)
	if err != nil {
		return "", fmt.Errorf("unrecognized Chrome version %q: %w", ver, err)
	}
	if major < MinChromeMajor {
		return "", fmt.Errorf("chrome or chromium %d+ is required (found %s)", MinChromeMajor, ver)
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
	return readAttachURLFrom(attachPortFile(home))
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

	// Check Chrome's SingletonLock symlink (points to "<hostname>-<pid>" on macOS/Linux).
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

// disablePasswordManager turns off the Chrome password manager in the profile at
// profileDir before Chrome starts. Its browser-level dialogs, such as "Change your
// password" after a login with a leaked test password, do not show in screenshots,
// but they take the next click.
func disablePasswordManager(profileDir string) error {
	path := filepath.Join(profileDir, "Default", "Preferences")
	prefs := map[string]any{}
	data, err := os.ReadFile(path)
	switch {
	case err == nil:
		dec := json.NewDecoder(bytes.NewReader(data))
		dec.UseNumber()
		if err := dec.Decode(&prefs); err != nil {
			return fmt.Errorf("parse Chrome preferences %s: %w", path, err)
		}
	case !errors.Is(err, fs.ErrNotExist):
		return fmt.Errorf("read Chrome preferences: %w", err)
	}
	profile, _ := prefs["profile"].(map[string]any)
	if profile == nil {
		profile = map[string]any{}
	}
	profile["password_manager_leak_detection"] = false
	prefs["profile"] = profile
	prefs["credentials_enable_service"] = false

	out, err := json.Marshal(prefs)
	if err != nil {
		return fmt.Errorf("encode Chrome preferences: %w", err)
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return fmt.Errorf("create Chrome profile: %w", err)
	}
	if err := os.WriteFile(path, out, 0o600); err != nil {
		return fmt.Errorf("write Chrome preferences: %w", err)
	}
	return nil
}
