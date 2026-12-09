package ff

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
)

// LoudnormStats holds EBU R128 loudness measurements from ffmpeg's loudnorm filter.
type LoudnormStats struct {
	InputI       string `json:"input_i"`
	InputTP      string `json:"input_tp"`
	InputLRA     string `json:"input_lra"`
	InputThresh  string `json:"input_thresh"`
	TargetOffset string `json:"target_offset"`
}

// MeasureLoudnorm runs ffmpeg's loudnorm analysis pass targeting I=-16:TP=-1.5:LRA=11.
func MeasureLoudnorm(ctx context.Context, mediaPath string) (LoudnormStats, error) {
	res, err := Run(ctx,
		"-hide_banner", "-nostats",
		"-i", mediaPath,
		"-vn",
		"-af", "loudnorm=I=-16:TP=-1.5:LRA=11:print_format=json",
		"-f", "null", "-",
	)
	if err != nil {
		return LoudnormStats{}, fmt.Errorf("loudnorm measurement on %s: %w", mediaPath, err)
	}
	return ParseLoudnormJSON(res.Stderr)
}

// ParseLoudnormJSON extracts and validates the trailing JSON block from ffmpeg loudnorm stderr.
func ParseLoudnormJSON(stderr string) (LoudnormStats, error) {
	start := strings.LastIndexByte(stderr, '{')
	end := strings.LastIndexByte(stderr, '}')
	if start < 0 || end <= start {
		return LoudnormStats{}, fmt.Errorf("no loudnorm JSON block in ffmpeg stderr")
	}
	var stats LoudnormStats
	if err := json.Unmarshal([]byte(stderr[start:end+1]), &stats); err != nil {
		return LoudnormStats{}, fmt.Errorf("decode loudnorm JSON: %w", err)
	}
	if strings.TrimSpace(stats.InputI) == "" {
		return LoudnormStats{}, fmt.Errorf("loudnorm JSON missing input_i")
	}
	if !strings.EqualFold(stats.InputI, "-inf") {
		if stats.InputTP == "" || stats.InputLRA == "" || stats.InputThresh == "" || stats.TargetOffset == "" {
			return LoudnormStats{}, fmt.Errorf("loudnorm JSON missing required measurement fields: %+v", stats)
		}
	}
	return stats, nil
}
