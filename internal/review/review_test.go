package review

import (
	"context"
	"encoding/binary"
	"image"
	"image/color"
	"image/png"
	"math"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/r13v/reel/internal/render"
	"github.com/r13v/reel/internal/scene"
	"github.com/r13v/reel/internal/tts"
)

func TestParsers(t *testing.T) {
	sil := parseSilences(`
[silencedetect @ 0x1] silence_start: 1.25
[silencedetect @ 0x1] silence_end: 3.10 | silence_duration: 1.85
`, 5.0)
	if len(sil) != 1 || sil[0].StartSec != 1.25 || sil[0].DurationSec != 1.85 {
		t.Fatalf("unexpected silences: %+v", sil)
	}

	frz := parseFreezes(`
[freezedetect @ 0x1] lavfi.freezedetect.freeze_start: 0.50
[freezedetect @ 0x1] lavfi.freezedetect.freeze_duration: 4.50
[freezedetect @ 0x1] lavfi.freezedetect.freeze_end: 5.00
`, 5.0)
	if len(frz) != 1 || frz[0].StartSec != 0.5 || frz[0].DurationSec != 4.5 {
		t.Fatalf("unexpected freezes: %+v", frz)
	}
}

func writeTestSlidePNG(t *testing.T, path string) {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, 1920, 1080))
	for y := range 1080 {
		for x := range 1920 {
			img.SetRGBA(x, y, color.RGBA{24, 48, 38, 255})
		}
	}
	f, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	_ = png.Encode(f, img)
	_ = f.Close()
}

func TestGenerateReportAndContactSheet(t *testing.T) {
	dir := t.TempDir()
	slidePath := filepath.Join(dir, "slide.png")
	writeTestSlidePNG(t, slidePath)

	wavPath := filepath.Join(dir, "tone.wav")
	audioDur := writeToneWAV(t, wavPath, 900*time.Millisecond)

	inputs := []render.BeatInput{
		{
			Index:         0,
			Beat:          scene.Beat{Card: &scene.Card{Kind: "title", Title: "Review Test"}, Say: "Review report verification test.", Chapter: "Intro"},
			AudioPath:     wavPath,
			AudioDuration: audioDur,
			SlidePath:     slidePath,
		},
	}

	outDir := filepath.Join(dir, "out")
	res, err := render.Render(context.Background(), inputs, render.Options{
		OutDir:   outDir,
		CacheDir: filepath.Join(dir, "render-cache"),
		Title:    "Review Test",
	})
	if err != nil {
		t.Fatalf("Render failed: %v", err)
	}

	reviewDir := filepath.Join(outDir, "review")
	rep, err := Generate(context.Background(), res.VideoPath, res.Timeline, []string{"unused rule"}, reviewDir)
	if err != nil {
		t.Fatalf("review.Generate failed: %v", err)
	}
	assertReviewOutputs(t, rep, reviewDir)
}

func assertReviewOutputs(t *testing.T, rep *Report, reviewDir string) {
	t.Helper()
	if rep.Width != 1920 || rep.Height != 1080 || rep.SAR != "1:1" || !rep.ColorBT709 {
		t.Fatalf("unexpected media metadata: %+v", rep)
	}
	if rep.Loudness.IntegratedLUFS == "" || rep.Loudness.IntegratedLUFS == "-inf" {
		t.Fatalf("expected measured loudness, got %+v", rep.Loudness)
	}
	if len(rep.Chapters) != 1 || rep.Chapters[0].Title != "Intro" {
		t.Fatalf("unexpected chapters: %+v", rep.Chapters)
	}

	sheetFile, err := os.Open(filepath.Join(reviewDir, "sheet.png"))
	if err != nil {
		t.Fatalf("open sheet.png: %v", err)
	}
	cfg, err := png.DecodeConfig(sheetFile)
	_ = sheetFile.Close()
	if err != nil || cfg.Width < 640 || cfg.Height < 360 {
		t.Fatalf("invalid contact sheet: %dx%d err=%v", cfg.Width, cfg.Height, err)
	}

	mdBytes, err := os.ReadFile(filepath.Join(reviewDir, "report.md"))
	if err != nil {
		t.Fatal(err)
	}
	md := string(mdBytes)
	if !strings.Contains(md, "Loudness (target loudnorm I=-16 LUFS)") || !strings.Contains(md, "Static Segments (> 4s)") || !strings.Contains(md, "## Warnings\n\n- unused rule\n") {
		t.Fatalf("report.md missing expected sections:\n%s", md)
	}
}

func writeToneWAV(t *testing.T, path string, dur time.Duration) time.Duration {
	t.Helper()
	const sampleRate = 24000
	n := int(dur.Seconds() * sampleRate)
	data := make([]byte, n*2)
	for i := range n {
		sample := int16(12000 * math.Sin(2*math.Pi*440*float64(i)/sampleRate))
		binary.LittleEndian.PutUint16(data[i*2:], uint16(sample))
	}
	pcm := tts.PCM{SampleRate: sampleRate, Channels: 1, Data: data}
	raw, err := tts.EncodeWAV(pcm)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, raw, 0o644); err != nil {
		t.Fatal(err)
	}
	return pcm.Duration()
}
