package main

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/r13v/reel/internal/config"
)

func TestConfigSetHelpAndValidation(t *testing.T) {
	cfgPath := filepath.Join(t.TempDir(), "config.yaml")
	t.Setenv("REEL_CONFIG_PATH", cfgPath)

	for _, flagArg := range []string{"-h", "--help"} {
		var out bytes.Buffer
		if err := run([]string{"config", "set", flagArg}, &out); err != nil {
			t.Fatalf("config set %s failed: %v", flagArg, err)
		}
		if !strings.Contains(out.String(), "reel config set") {
			t.Fatalf("expected usage for config set %s, got %q", flagArg, out.String())
		}
	}

	var errOut bytes.Buffer
	if err := runConfig([]string{"set", "gemini"}, configIO{
		stdin:  strings.NewReader(""),
		stdout: &errOut,
		stderr: &errOut,
		isTTY:  func() bool { return false },
	}); err == nil || !strings.Contains(err.Error(), "interactive setup requires a terminal") {
		t.Fatalf("expected non-TTY error, got %v", err)
	}

	if err := runConfig([]string{"set", "gemini", "--base-url", "http://127.0.0.1:8880/v1"}, configIO{
		stdout: &errOut,
		stderr: &errOut,
	}); err == nil || !strings.Contains(err.Error(), "only supported for openai") {
		t.Fatalf("expected base-url rejection for gemini, got %v", err)
	}

	if err := runConfig([]string{"set", "openai", "--base-url", "ftp://invalid"}, configIO{
		stdout: &errOut,
		stderr: &errOut,
	}); err == nil || !strings.Contains(err.Error(), "valid http:// or https:// URL") {
		t.Fatalf("expected invalid base-url error, got %v", err)
	}

	var out bytes.Buffer
	if err := run([]string{"config", "set", "--model", "gemini-pre-flag", "gemini"}, &out); err != nil {
		t.Fatalf("config set --model <id> <provider> failed: %v", err)
	}
	cfgPre, _, err := config.Load(cfgPath)
	if err != nil || cfgPre.Providers["gemini"].Model != "gemini-pre-flag" {
		t.Fatalf("expected gemini model updated via flag-before-provider, got %+v err=%v", cfgPre, err)
	}
}

func TestConfigSetUnsetPathNonInteractive(t *testing.T) {
	cfgPath := filepath.Join(t.TempDir(), "config.yaml")
	t.Setenv("REEL_CONFIG_PATH", cfgPath)

	// path subcommand
	var out bytes.Buffer
	if err := run([]string{"config", "path"}, &out); err != nil {
		t.Fatalf("config path failed: %v", err)
	}
	if strings.TrimSpace(out.String()) != cfgPath {
		t.Fatalf("expected %q, got %q", cfgPath, out.String())
	}

	// Pre-seed a secret API key, then update --model non-interactively and verify key is preserved.
	const secretKey = "super-secret-gemini-key-xyz"
	if err := config.Save(cfgPath, &config.Config{
		Providers: map[string]config.ProviderConfig{
			"gemini": {APIKey: secretKey},
		},
	}); err != nil {
		t.Fatal(err)
	}

	out.Reset()
	if err := run([]string{"config", "set", "gemini", "--model", "gemini-3.8-flash-tts"}, &out); err != nil {
		t.Fatalf("config set --model failed: %v", err)
	}
	if strings.Contains(out.String(), secretKey) {
		t.Fatalf("secret leaked in stdout: %s", out.String())
	}

	// Also set openai base-url + model non-interactively.
	out.Reset()
	if err := run([]string{"config", "set", "openai", "--model", "kokoro", "--base-url", "http://127.0.0.1:8880/v1"}, &out); err != nil {
		t.Fatalf("config set openai failed: %v", err)
	}

	cfg, exists, err := config.Load(cfgPath)
	if err != nil || !exists {
		t.Fatalf("Load failed: exists=%v err=%v", exists, err)
	}
	if cfg.Providers["gemini"].APIKey != secretKey || cfg.Providers["gemini"].Model != "gemini-3.8-flash-tts" {
		t.Fatalf("unexpected gemini config: %+v", cfg.Providers["gemini"])
	}
	if cfg.Providers["openai"].Model != "kokoro" || cfg.Providers["openai"].BaseURL != "http://127.0.0.1:8880/v1" {
		t.Fatalf("unexpected openai config: %+v", cfg.Providers["openai"])
	}

	// unset gemini
	out.Reset()
	if err := run([]string{"config", "unset", "gemini"}, &out); err != nil {
		t.Fatalf("config unset failed: %v", err)
	}
	cfg, _, err = config.Load(cfgPath)
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := cfg.Providers["gemini"]; ok {
		t.Fatalf("expected gemini removed, got %+v", cfg.Providers)
	}
}

func TestConfigSetInteractivePrompt(t *testing.T) {
	cfgPath := filepath.Join(t.TempDir(), "config.yaml")
	t.Setenv("REEL_CONFIG_PATH", cfgPath)

	const secretKey = "tty-secret-key-999"
	var stdout, stderr bytes.Buffer
	err := runConfig([]string{"set", "gemini"}, configIO{
		stdin:        strings.NewReader("gemini-3.8-flash-tts\n"),
		stdout:       &stdout,
		stderr:       &stderr,
		isTTY:        func() bool { return true },
		readPassword: func() ([]byte, error) { return []byte(secretKey), nil },
	})
	if err != nil {
		t.Fatalf("interactive config set failed: %v", err)
	}
	if strings.Contains(stdout.String(), secretKey) || strings.Contains(stderr.String(), secretKey) {
		t.Fatalf("secret leaked in interactive output: stdout=%q stderr=%q", stdout.String(), stderr.String())
	}

	mode, tooPermissive, err := config.CheckPermissions(cfgPath)
	if err != nil || mode != 0o600 || tooPermissive {
		t.Fatalf("expected 0600 permissions, got %04o (tooPermissive=%v err=%v)", mode, tooPermissive, err)
	}
	cfg, _, err := config.Load(cfgPath)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Providers["gemini"].APIKey != secretKey || cfg.Providers["gemini"].Model != "gemini-3.8-flash-tts" {
		t.Fatalf("unexpected saved config: %+v", cfg.Providers["gemini"])
	}
}

func TestStatusOutputNoSecretLeak(t *testing.T) {
	cfgPath := filepath.Join(t.TempDir(), "config.yaml")
	const (
		gemSecret = "secret-gemini-never-print-123"
		elSecret  = "secret-eleven-never-print-456"
	)
	if err := config.Save(cfgPath, &config.Config{
		Providers: map[string]config.ProviderConfig{
			"gemini":     {APIKey: gemSecret, Model: "gemini-3.8-flash-tts"},
			"openai":     {Model: "kokoro", BaseURL: "http://127.0.0.1:8880/v1"},
			"elevenlabs": {APIKey: elSecret},
		},
	}); err != nil {
		t.Fatal(err)
	}
	// Make config world-readable to verify permission warning.
	if err := os.Chmod(cfgPath, 0o644); err != nil {
		t.Fatal(err)
	}

	// Isolate working directory so repo .env (if any) doesn't affect assertions.
	emptyDir := t.TempDir()
	origWD, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Chdir(emptyDir); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chdir(origWD) })

	t.Setenv("REEL_CONFIG_PATH", cfgPath)
	t.Setenv("GEMINI_API_KEY", "")
	t.Setenv("GEMINI_TTS_MODEL", "")
	t.Setenv("OPENAI_API_KEY", "")
	t.Setenv("OPENAI_TTS_MODEL", "")
	t.Setenv("OPENAI_BASE_URL", "")
	t.Setenv("ELEVENLABS_API_KEY", "")
	t.Setenv("ELEVENLABS_MODEL", "")

	var out bytes.Buffer
	if err := runStatus(context.Background(), nil, &out); err != nil {
		t.Fatalf("runStatus failed: %v\noutput:\n%s", err, out.String())
	}
	got := out.String()

	for _, secret := range []string{gemSecret, elSecret} {
		if strings.Contains(got, secret) {
			t.Fatalf("secret %q leaked in reel status output:\n%s", secret, got)
		}
	}
	for _, want := range []string{
		"reel:",
		"chrome:   ok",
		"ffmpeg:   ok (embedded,",
		"profile:",
		"WARNING: mode 0644",
		"theme:    default (accent=#3b82f6, background=#09090b, text=#f8fafc)",
		"gemini:     ready (key: " + cfgPath + ", model: gemini-3.8-flash-tts)",
		"openai:     ready (base_url: http://127.0.0.1:8880/v1, model: kokoro)",
		"elevenlabs: ready (key: " + cfgPath + ", model: not set",
		"say:",
		"espeak:",
	} {
		if !strings.Contains(got, want) {
			t.Fatalf("expected %q in status output:\n%s", want, got)
		}
	}

	// Extra arg fails fast.
	if err := runStatus(context.Background(), []string{"extra"}, &bytes.Buffer{}); err == nil {
		t.Fatal("expected usage error on extra arg")
	}

	// Missing Chrome binary fails non-zero.
	t.Setenv("REEL_CHROME_PATH", filepath.Join(t.TempDir(), "missing-chrome"))
	var failOut bytes.Buffer
	if err := runStatus(context.Background(), nil, &failOut); err == nil {
		t.Fatal("expected non-zero error when Chrome is missing")
	}
	if !strings.Contains(failOut.String(), "chrome:   error") {
		t.Fatalf("expected chrome error line, got:\n%s", failOut.String())
	}

	// Corrupt config.yaml is reported clearly on config and tts lines.
	t.Setenv("REEL_CHROME_PATH", "")
	if err := os.WriteFile(cfgPath, []byte("bogus_field: true\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	var corruptOut bytes.Buffer
	if err := runStatus(context.Background(), nil, &corruptOut); err != nil {
		t.Fatalf("runStatus with healthy chrome/ffmpeg should still return nil, got %v", err)
	}
	if !strings.Contains(corruptOut.String(), "config:   "+cfgPath+" (error:") ||
		!strings.Contains(corruptOut.String(), "error loading env/config:") {
		t.Fatalf("expected corrupt config error reported, got:\n%s", corruptOut.String())
	}
}

func TestConfigThemeCommand(t *testing.T) {
	cfgPath := filepath.Join(t.TempDir(), "config.yaml")
	t.Setenv("REEL_CONFIG_PATH", cfgPath)

	var out bytes.Buffer
	if err := run([]string{"config", "theme"}, &out); err != nil {
		t.Fatalf("config theme (no flags) failed: %v", err)
	}
	if !strings.Contains(out.String(), "default (accent=#3b82f6, background=#09090b, text=#f8fafc)") {
		t.Fatalf("unexpected default theme output: %q", out.String())
	}

	out.Reset()
	if err := run([]string{"config", "theme", "--help"}, &out); err != nil {
		t.Fatalf("config theme --help failed: %v", err)
	}

	if err := run([]string{"config", "theme", "--accent", "#123"}, &bytes.Buffer{}); err == nil || !strings.Contains(err.Error(), "theme.accent") {
		t.Fatalf("expected invalid hex error, got %v", err)
	}

	if err := run([]string{"config", "theme", "--reset", "--accent", "#112233"}, &bytes.Buffer{}); err == nil || !strings.Contains(err.Error(), "cannot be combined") {
		t.Fatalf("expected reset conflict error, got %v", err)
	}

	out.Reset()
	if err := run([]string{"config", "theme", "--accent", "#a855f7", "--background", "#0a0a0f"}, &out); err != nil {
		t.Fatalf("config theme update failed: %v", err)
	}
	if !strings.Contains(out.String(), "accent=#a855f7, background=#0a0a0f, text=#f8fafc") {
		t.Fatalf("unexpected theme update output: %q", out.String())
	}

	cfg, _, err := config.Load(cfgPath)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Theme.Accent != "#a855f7" || cfg.Theme.Background != "#0a0a0f" || cfg.Theme.Text != "" {
		t.Fatalf("unexpected saved theme: %+v", cfg.Theme)
	}

	out.Reset()
	if err := run([]string{"config", "theme", "--reset"}, &out); err != nil {
		t.Fatalf("config theme --reset failed: %v", err)
	}
	cfg, _, err = config.Load(cfgPath)
	if err != nil {
		t.Fatal(err)
	}
	if !cfg.Theme.IsZero() {
		t.Fatalf("expected zero theme after reset, got %+v", cfg.Theme)
	}
}
