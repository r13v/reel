package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"runtime"
	"strings"

	"github.com/r13v/reel/internal/browser"
	"github.com/r13v/reel/internal/config"
	"github.com/r13v/reel/internal/ff"
	"github.com/r13v/reel/internal/tts"
)

func runStatus(ctx context.Context, args []string, stdout io.Writer) error {
	if len(args) != 0 {
		return errors.New("usage: reel status")
	}

	var coreErrs []string

	fmt.Fprintf(stdout, "reel:     %s (%s/%s)\n", version, runtime.GOOS, runtime.GOARCH)

	chromeLine, chromeErr := checkChromeStatus(ctx)
	fmt.Fprintf(stdout, "chrome:   %s\n", chromeLine)
	if chromeErr != nil {
		coreErrs = append(coreErrs, fmt.Sprintf("chrome: %v", chromeErr))
	}

	ffLine, ffErr := checkFFmpegStatus(ctx)
	fmt.Fprintf(stdout, "ffmpeg:   %s\n", ffLine)
	if ffErr != nil {
		coreErrs = append(coreErrs, fmt.Sprintf("ffmpeg: %v", ffErr))
	}

	if profileDir, err := browser.DefaultProfileDir(); err != nil {
		fmt.Fprintf(stdout, "profile:  error (%v)\n", err)
	} else {
		fmt.Fprintf(stdout, "profile:  %s (%s)\n", profileDir, browser.ProfileStatus(profileDir))
	}

	configLine, userCfg := checkConfigStatus()
	fmt.Fprintf(stdout, "config:   %s\n", configLine)
	if userCfg != nil {
		fmt.Fprintf(stdout, "theme:    %s\n", formatThemeSummary(userCfg.Theme))
	} else {
		fmt.Fprintf(stdout, "theme:    %s\n", formatThemeSummary(config.Config{}.Theme))
	}

	fmt.Fprintln(stdout, "tts:")
	writeTTSStatus(stdout)

	if len(coreErrs) > 0 {
		return errors.New(strings.Join(coreErrs, "; "))
	}
	return nil
}

func checkChromeStatus(ctx context.Context) (string, error) {
	ver, err := browser.CheckChrome(ctx)
	if err != nil {
		return fmt.Sprintf("error (%v)", err), err
	}
	bin, err := browser.ChromePath()
	if err != nil {
		return fmt.Sprintf("error (%v)", err), err
	}
	return fmt.Sprintf("ok (%s, %s)", ver, bin), nil
}

func checkFFmpegStatus(ctx context.Context) (string, error) {
	bin, err := ff.Path()
	if err != nil {
		return fmt.Sprintf("error (%v)", err), err
	}
	res, err := ff.Run(ctx, "-version")
	if err != nil {
		return fmt.Sprintf("error (%v)", err), err
	}
	verLine := firstLine(res.Stdout)
	if verLine == "" {
		verLine = "unknown version"
	}
	return fmt.Sprintf("ok (embedded, %s, %s)", bin, verLine), nil
}

func checkConfigStatus() (string, *config.Config) {
	cfgPath, err := config.DefaultPath()
	if err != nil {
		return fmt.Sprintf("error (%v)", err), nil
	}
	cfg, exists, loadErr := config.Load(cfgPath)
	if !exists && loadErr == nil {
		return fmt.Sprintf("%s (not created yet)", cfgPath), cfg
	}
	if loadErr != nil {
		return fmt.Sprintf("%s (error: %v)", cfgPath, loadErr), nil
	}
	mode, tooPermissive, err := config.CheckPermissions(cfgPath)
	if err != nil {
		return fmt.Sprintf("%s (error: %v)", cfgPath, err), cfg
	}
	if tooPermissive {
		return fmt.Sprintf("%s (present, WARNING: mode %04o — run chmod 600 %s)", cfgPath, mode, cfgPath), cfg
	}
	return fmt.Sprintf("%s (present, %04o)", cfgPath, mode), cfg
}

func writeTTSStatus(stdout io.Writer) {
	cwd, err := os.Getwd()
	if err != nil {
		cwd = ""
	}
	env, envErr := tts.LoadEnv(cwd)
	if envErr != nil {
		fmt.Fprintf(stdout, "  error loading env/config: %v\n", envErr)
	}

	writeCloudProviderStatus(stdout, "gemini", "GEMINI_API_KEY", "GEMINI_TTS_MODEL", env)
	writeOpenAIStatus(stdout, env)
	writeCloudProviderStatus(stdout, "elevenlabs", "ELEVENLABS_API_KEY", "ELEVENLABS_MODEL", env)

	if runtime.GOOS == "darwin" {
		fmt.Fprintln(stdout, "  say:        ready (macOS /usr/bin/say)")
	} else {
		fmt.Fprintln(stdout, "  say:        unavailable (macOS only)")
	}

	if path, err := exec.LookPath("espeak-ng"); err == nil {
		fmt.Fprintf(stdout, "  espeak:     ready (%s)\n", path)
	} else {
		fmt.Fprintln(stdout, "  espeak:     not installed (install espeak-ng)")
	}
}

func writeCloudProviderStatus(stdout io.Writer, provider, keyVar, modelVar string, env tts.Env) {
	keySrc := env.Source(keyVar)
	if keySrc == "" {
		fmt.Fprintf(stdout, "  %-11s not configured (run: reel config set %s)\n", provider+":", provider)
		return
	}
	modelDesc := formatModelStatus(provider, env.Get(modelVar))
	fmt.Fprintf(stdout, "  %-11s ready (key: %s, model: %s)\n", provider+":", keySrc, modelDesc)
}

func writeOpenAIStatus(stdout io.Writer, env tts.Env) {
	keySrc := env.Source("OPENAI_API_KEY")
	baseURL := env.Get("OPENAI_BASE_URL")
	if keySrc == "" && baseURL == "" {
		fmt.Fprintln(stdout, "  openai:     not configured (run: reel config set openai)")
		return
	}
	var parts []string
	if keySrc != "" {
		parts = append(parts, "key: "+keySrc)
	}
	if baseURL != "" {
		parts = append(parts, "base_url: "+baseURL)
	}
	parts = append(parts, "model: "+formatModelStatus("openai", env.Get("OPENAI_TTS_MODEL")))
	fmt.Fprintf(stdout, "  openai:     ready (%s)\n", strings.Join(parts, ", "))
}

func formatModelStatus(provider, model string) string {
	if model != "" {
		return model
	}
	return fmt.Sprintf("not set — set voice.model or reel config set %s", provider)
}

func firstLine(s string) string {
	s = strings.TrimSpace(s)
	if idx := strings.IndexByte(s, '\n'); idx >= 0 {
		return strings.TrimSpace(s[:idx])
	}
	return s
}
