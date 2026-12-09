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

type espeakProvider struct {
	bin string
}

func (p *espeakProvider) Synthesize(ctx context.Context, req Request) (PCM, error) {
	dir, err := os.MkdirTemp("", "reel-espeak-*")
	if err != nil {
		return PCM{}, fmt.Errorf("create temp dir for espeak-ng: %w", err)
	}
	defer os.RemoveAll(dir)

	inPath := filepath.Join(dir, "input.txt")
	outPath := filepath.Join(dir, "output.wav")
	if err := os.WriteFile(inPath, []byte(req.Text), 0o600); err != nil {
		return PCM{}, fmt.Errorf("write espeak-ng input: %w", err)
	}

	args := []string{"-f", inPath, "-w", outPath}
	if req.Voice != "" {
		args = append(args, "-v", req.Voice)
	}

	//nolint:gosec // G204: bin is resolved via exec.LookPath("espeak-ng") at synthesizer init
	cmd := exec.CommandContext(ctx, p.bin, args...)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		return PCM{}, fmt.Errorf("espeak-ng failed (%w): %s", err, strings.TrimSpace(stderr.String()))
	}

	raw, err := os.ReadFile(outPath)
	if err != nil {
		return PCM{}, fmt.Errorf("read espeak-ng output: %w", err)
	}
	pcm, err := DecodeWAV(raw)
	if err != nil {
		return PCM{}, fmt.Errorf("decode espeak-ng WAV: %w", err)
	}
	return pcm, nil
}
