package ff

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
)

var (
	extractOnce sync.Once
	extractPath string
	errExtract  error
)

type Result struct {
	Stdout string
	Stderr string
}

func Path() (string, error) {
	extractOnce.Do(func() {
		extractPath, errExtract = extractBinary()
	})
	return extractPath, errExtract
}

func extractBinary() (string, error) {
	if len(ffmpegBin) == 0 {
		return "", fmt.Errorf("embedded ffmpeg binary is empty")
	}
	cacheDir, err := os.UserCacheDir()
	if err != nil {
		return "", fmt.Errorf("resolve user cache dir: %w", err)
	}
	sum := sha256.Sum256(ffmpegBin)
	targetDir := filepath.Join(cacheDir, "reel")
	target := filepath.Join(targetDir, "ffmpeg-"+hex.EncodeToString(sum[:6]))

	if info, err := os.Stat(target); err == nil && info.Mode().IsRegular() && info.Size() == int64(len(ffmpegBin)) {
		return target, nil
	}

	if err := os.MkdirAll(targetDir, 0o750); err != nil {
		return "", fmt.Errorf("create cache dir %s: %w", targetDir, err)
	}
	tmp, err := os.CreateTemp(targetDir, "ffmpeg-*.tmp")
	if err != nil {
		return "", fmt.Errorf("create temp ffmpeg file: %w", err)
	}
	tmpName := tmp.Name()
	cleanup := true
	defer func() {
		if cleanup {
			_ = os.Remove(tmpName)
		}
	}()

	if _, err := tmp.Write(ffmpegBin); err != nil {
		_ = tmp.Close()
		return "", fmt.Errorf("write embedded ffmpeg: %w", err)
	}
	if err := tmp.Chmod(0o755); err != nil {
		_ = tmp.Close()
		return "", fmt.Errorf("chmod embedded ffmpeg: %w", err)
	}
	if err := tmp.Close(); err != nil {
		return "", fmt.Errorf("close embedded ffmpeg: %w", err)
	}
	if err := os.Rename(tmpName, target); err != nil {
		return "", fmt.Errorf("install embedded ffmpeg to %s: %w", target, err)
	}
	cleanup = false
	return target, nil
}

type RawResult struct {
	Stdout []byte
	Stderr string
}

func RunRaw(ctx context.Context, args ...string) (RawResult, error) {
	bin, err := Path()
	if err != nil {
		return RawResult{}, err
	}
	cmd := exec.CommandContext(ctx, bin, args...)
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	err = cmd.Run()
	res := RawResult{Stdout: stdout.Bytes(), Stderr: stderr.String()}
	if err != nil {
		return res, fmt.Errorf("ffmpeg failed (%w): %s", err, tailLines(res.Stderr, 15))
	}
	return res, nil
}

func Run(ctx context.Context, args ...string) (Result, error) {
	bin, err := Path()
	if err != nil {
		return Result{}, err
	}
	cmd := exec.CommandContext(ctx, bin, args...)
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	err = cmd.Run()
	res := Result{Stdout: stdout.String(), Stderr: stderr.String()}
	if err != nil {
		return res, fmt.Errorf("ffmpeg failed (%w): %s", err, tailLines(res.Stderr, 15))
	}
	return res, nil
}

func tailLines(s string, maxLines int) string {
	s = strings.TrimSpace(s)
	if s == "" {
		return "no stderr output"
	}
	lines := strings.Split(s, "\n")
	if len(lines) > maxLines {
		lines = lines[len(lines)-maxLines:]
	}
	return strings.Join(lines, "\n")
}
