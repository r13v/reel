package review

import (
	"context"
	"fmt"
	"image"
	"image/color"
	"image/draw"
	"image/png"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/r13v/reel/internal/ff"
	"github.com/r13v/reel/internal/render"
)

const stripGap = 8

type ActionReport struct {
	Beat   int     `json:"beat"`
	Kind   string  `json:"kind"`
	Target string  `json:"target,omitempty"`
	AtSec  float64 `json:"at_sec"`
	Strip  string  `json:"strip"`
}

func buildActionStrips(ctx context.Context, videoPath string, tl render.Timeline, reviewDir string) ([]ActionReport, error) {
	var reports []ActionReport
	var strips [][]int64
	var frames []int64
	for _, b := range tl.Beats {
		for i, a := range b.Actions {
			strip := []int64{a.Before, a.Input, a.After}
			strips = append(strips, strip)
			frames = append(frames, strip...)
			reports = append(reports, ActionReport{
				Beat: b.Index, Kind: a.Kind, Target: a.Target,
				AtSec: round3(float64(a.Input) / float64(tl.FPS)),
				Strip: filepath.Join("actions", fmt.Sprintf("beat_%02d_%02d_%s.png", b.Index, i+1, a.Kind)),
			})
		}
	}
	if len(reports) == 0 {
		return nil, nil
	}
	slices.Sort(frames)
	frames = slices.Compact(frames)

	actionsDir := filepath.Join(reviewDir, "actions")
	if err := os.MkdirAll(actionsDir, 0o750); err != nil {
		return nil, fmt.Errorf("create %s: %w", actionsDir, err)
	}
	tmpDir, err := os.MkdirTemp("", "reel-actions-*")
	if err != nil {
		return nil, fmt.Errorf("create action frames dir: %w", err)
	}
	defer os.RemoveAll(tmpDir)
	files, err := extractFrames(ctx, videoPath, frames, tmpDir)
	if err != nil {
		return nil, err
	}
	for i, strip := range strips {
		parts := make([]string, len(strip))
		for j, n := range strip {
			parts[j] = files[n]
		}
		if err := writeStrip(parts, filepath.Join(reviewDir, reports[i].Strip)); err != nil {
			return nil, fmt.Errorf("action strip %s: %w", reports[i].Strip, err)
		}
	}
	return reports, nil
}

func extractFrames(ctx context.Context, videoPath string, frames []int64, dir string) (map[int64]string, error) {
	terms := make([]string, len(frames))
	files := make(map[int64]string, len(frames))
	for i, n := range frames {
		terms[i] = fmt.Sprintf("eq(n,%d)", n)
		files[n] = filepath.Join(dir, fmt.Sprintf("%06d.png", i+1))
	}
	if _, err := ff.Run(ctx,
		"-y", "-loglevel", "error",
		"-i", videoPath,
		"-vf", fmt.Sprintf("select='%s',scale=-2:360:flags=bilinear", strings.Join(terms, "+")),
		"-fps_mode", "passthrough",
		"-c:v", "png", "-compression_level", "1", "-pred", "none",
		filepath.Join(dir, "%06d.png"),
	); err != nil {
		return nil, fmt.Errorf("extract action frames: %w", err)
	}
	return files, nil
}

func writeStrip(parts []string, outPath string) error {
	var strip *image.RGBA
	for i, p := range parts {
		img, err := readPNG(p)
		if err != nil {
			return err
		}
		size := img.Bounds().Size()
		if strip == nil {
			strip = image.NewRGBA(image.Rect(0, 0, len(parts)*(size.X+stripGap)-stripGap, size.Y))
			draw.Draw(strip, strip.Bounds(), image.NewUniform(color.White), image.Point{}, draw.Src)
		}
		at := image.Rectangle{Max: size}.Add(image.Pt(i*(size.X+stripGap), 0))
		draw.Draw(strip, at, img, img.Bounds().Min, draw.Src)
	}
	f, err := os.Create(outPath)
	if err != nil {
		return err
	}
	if err := (&png.Encoder{CompressionLevel: png.BestSpeed}).Encode(f, strip); err != nil {
		_ = f.Close()
		return err
	}
	return f.Close()
}

func readPNG(path string) (image.Image, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	return png.Decode(f)
}

func formatActions(b *strings.Builder, actions []ActionReport) {
	b.WriteString("## Actions\n\n")
	if len(actions) == 0 {
		b.WriteString("- None.\n\n")
		return
	}
	b.WriteString("Each strip shows the frame before the input, at the input, and after the action.\n\n")
	b.WriteString("| Beat | Time | Action | Strip |\n|---|---|---|---|\n")
	cell := strings.NewReplacer("|", "\\|", "\n", " ")
	for _, a := range actions {
		fmt.Fprintf(b, "| %d | %.2fs | %s | `%s` |\n", a.Beat, a.AtSec, cell.Replace(strings.TrimSpace(a.Kind+" "+a.Target)), a.Strip)
	}
	b.WriteString("\n")
}
