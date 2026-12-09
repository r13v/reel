package tts

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
)

type sayProvider struct{}

func (p *sayProvider) Synthesize(ctx context.Context, req Request) (PCM, error) {
	dir, err := os.MkdirTemp("", "reel-say-*")
	if err != nil {
		return PCM{}, fmt.Errorf("create temp dir for say: %w", err)
	}
	defer os.RemoveAll(dir)

	inPath := filepath.Join(dir, "input.txt")
	outPath := filepath.Join(dir, "output.wav")
	if err := os.WriteFile(inPath, []byte(req.Text), 0o600); err != nil {
		return PCM{}, fmt.Errorf("write say input: %w", err)
	}

	args := []string{"-f", inPath, "-o", outPath, "--data-format=LEI16@24000"}
	if req.Voice != "" {
		args = append(args, "-v", req.Voice)
	}

	cmd := exec.CommandContext(ctx, "/usr/bin/say", args...)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		return PCM{}, fmt.Errorf("macOS say failed (%w): %s", err, strings.TrimSpace(stderr.String()))
	}

	raw, err := os.ReadFile(outPath)
	if err != nil {
		return PCM{}, fmt.Errorf("read say output: %w", err)
	}
	pcm, err := DecodeWAV(raw)
	if err != nil {
		return PCM{}, fmt.Errorf("decode say WAV: %w", err)
	}
	return pcm, nil
}
