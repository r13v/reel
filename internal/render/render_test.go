package render

import (
	"context"
	"encoding/binary"
	"image"
	"image/color"
	"image/jpeg"
	"image/png"
	"math"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/r13v/reel/internal/browser"
	"github.com/r13v/reel/internal/ff"
	"github.com/r13v/reel/internal/scene"
	"github.com/r13v/reel/internal/tts"
)

func writeSolidJPEG(t *testing.T, path string, w, h int, c color.RGBA) {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			img.SetRGBA(x, y, c)
		}
	}
	f, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if err := jpeg.Encode(f, img, &jpeg.Options{Quality: 90}); err != nil {
		t.Fatal(err)
	}
}

func writeSolidPNG(t *testing.T, path string, w, h int, c color.RGBA) {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			img.SetRGBA(x, y, c)
		}
	}
	f, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if err := png.Encode(f, img); err != nil {
		t.Fatal(err)
	}
}

func TestTimelineAndTextOutputs(t *testing.T) {
	inputs := []BeatInput{
		{
			Index: 0,
			Beat: scene.Beat{
				Card:     &scene.Card{Kind: "title", Title: "Demo"},
				Chapter:  "Intro",
				Duration: &scene.Duration{Duration: 2 * time.Second},
			},
		},
		{
			Index:         1,
			Beat:          scene.Beat{Say: "First spoken beat.", Chapter: "Before"},
			AudioDuration: 1800 * time.Millisecond,
			Capture:       browser.BeatCapture{ActualDuration: 2000 * time.Millisecond},
		},
		{
			Index:         2,
			Beat:          scene.Beat{Say: "Second spoken beat."},
			AudioDuration: 1500 * time.Millisecond,
			Capture:       browser.BeatCapture{ActualDuration: 1400 * time.Millisecond},
		},
	}

	tl, err := BuildTimeline(inputs)
	if err != nil {
		t.Fatalf("BuildTimeline failed: %v", err)
	}
	if tl.TotalDuration != 5500*time.Millisecond {
		t.Fatalf("TotalDuration = %v, want 5.5s", tl.TotalDuration)
	}
	if tl.Beats[1].Start != 2*time.Second || tl.Beats[1].Drift != 200*time.Millisecond {
		t.Fatalf("unexpected beat 1 timing: %+v", tl.Beats[1])
	}
	if tl.Beats[2].Start != 4*time.Second || tl.Beats[2].Drift != 0 {
		t.Fatalf("unexpected beat 2 timing: %+v", tl.Beats[2])
	}
	if len(tl.Chapters) != 2 || tl.Chapters[0].End != 2*time.Second || tl.Chapters[1].End != 5500*time.Millisecond {
		t.Fatalf("unexpected chapters: %+v", tl.Chapters)
	}

	dir := t.TempDir()
	srtPath := filepath.Join(dir, "video.srt")
	vttPath := filepath.Join(dir, "video.vtt")
	trPath := filepath.Join(dir, "transcript.md")
	if err := WriteSRT(tl, scene.DesktopViewport, srtPath); err != nil {
		t.Fatal(err)
	}
	if err := WriteVTT(tl, scene.DesktopViewport, vttPath); err != nil {
		t.Fatal(err)
	}
	if err := WriteTranscript(tl, "My Demo", trPath); err != nil {
		t.Fatal(err)
	}

	srt, _ := os.ReadFile(srtPath)
	if !strings.Contains(string(srt), "00:00:02,000 --> 00:00:03,800") || !strings.Contains(string(srt), "First spoken beat.") {
		t.Fatalf("unexpected SRT:\n%s", srt)
	}
	vtt, _ := os.ReadFile(vttPath)
	if !strings.HasPrefix(string(vtt), "WEBVTT\n\n") || !strings.Contains(string(vtt), "00:00:04.000 --> 00:00:05.500") {
		t.Fatalf("unexpected VTT:\n%s", vtt)
	}
	tr, _ := os.ReadFile(trPath)
	if !strings.Contains(string(tr), "## Before") || !strings.Contains(string(tr), "Second spoken beat.") {
		t.Fatalf("unexpected transcript:\n%s", tr)
	}
}

func TestFrameQuantizationAndMultilineSubtitles(t *testing.T) {
	// 15 beats each with non-60fps-aligned duration (1005ms = 60.3 frames -> quantized to 61 frames).
	inputs := make([]BeatInput, 15)
	for i := range inputs {
		inputs[i] = BeatInput{
			Index: i,
			Beat: scene.Beat{
				Say: "Line one.\n\nLine two.",
			},
			AudioDuration: 1005 * time.Millisecond,
			Capture:       browser.BeatCapture{ActualDuration: 1005 * time.Millisecond},
		}
	}
	tl, err := BuildTimeline(inputs)
	if err != nil {
		t.Fatalf("BuildTimeline failed: %v", err)
	}
	if tl.TotalFrames != 15*61 {
		t.Fatalf("TotalFrames = %d, want %d", tl.TotalFrames, 15*61)
	}
	// Exact cumulative frame check: beat end always equals next beat start and total matches TotalFrames/60.
	var sumFrames int64
	for i, b := range tl.Beats {
		if b.Frames != 61 {
			t.Fatalf("beat %d frames = %d, want 61", i, b.Frames)
		}
		sumFrames += b.Frames
		if i+1 < len(tl.Beats) && b.End != tl.Beats[i+1].Start {
			t.Fatalf("gap between beat %d end %v and beat %d start %v", i, b.End, i+1, tl.Beats[i+1].Start)
		}
	}
	if tl.Beats[len(tl.Beats)-1].End != tl.TotalDuration || sumFrames != tl.TotalFrames {
		t.Fatalf("cumulative end mismatch: last=%v total=%v frames=%d/%d",
			tl.Beats[len(tl.Beats)-1].End, tl.TotalDuration, sumFrames, tl.TotalFrames)
	}

	dir := t.TempDir()
	srtPath := filepath.Join(dir, "multi.srt")
	vttPath := filepath.Join(dir, "multi.vtt")
	if err := WriteSRT(tl, scene.DesktopViewport, srtPath); err != nil {
		t.Fatal(err)
	}
	if err := WriteVTT(tl, scene.DesktopViewport, vttPath); err != nil {
		t.Fatal(err)
	}
	srt, _ := os.ReadFile(srtPath)
	vtt, _ := os.ReadFile(vttPath)
	if !strings.Contains(string(srt), "Line one. Line two.") || strings.Contains(string(srt), "Line one.\n\nLine two.") {
		t.Fatalf("SRT did not collapse blank lines:\n%s", srt)
	}
	if !strings.Contains(string(vtt), "Line one. Line two.") || strings.Contains(string(vtt), "Line one.\n\nLine two.") {
		t.Fatalf("VTT did not collapse blank lines:\n%s", vtt)
	}
}

func TestRenderPipelineWithZoomOverlayChaptersAndCache(t *testing.T) {
	dir := t.TempDir()
	cacheDir := filepath.Join(dir, "render-cache")
	outDir := filepath.Join(dir, "out")

	slidePNG := filepath.Join(dir, "slide.png")
	writeSolidPNG(t, slidePNG, 1920, 1080, color.RGBA{18, 32, 28, 255})

	frame1 := filepath.Join(dir, "f1.jpg")
	frame2 := filepath.Join(dir, "f2.jpg")
	writeSolidJPEG(t, frame1, 1920, 1080, color.RGBA{240, 240, 234, 255})
	writeSolidJPEG(t, frame2, 1920, 1080, color.RGBA{220, 234, 224, 255})

	overlayPNG := filepath.Join(dir, "overlay.png")
	writeSolidPNG(t, overlayPNG, 1920, 1080, color.RGBA{0, 200, 100, 40})

	wavPath := filepath.Join(dir, "spoken.wav")
	audioDur := writeToneWAV(t, wavPath, 800*time.Millisecond)

	inputs := []BeatInput{
		{
			Index: 0,
			Beat: scene.Beat{
				Card:     &scene.Card{Kind: "title", Title: "Saved Views"},
				Chapter:  "Intro",
				Duration: &scene.Duration{Duration: 1 * time.Second},
			},
			SlidePath: slidePNG,
		},
		{
			Index:         1,
			Beat:          scene.Beat{Say: "Filter to open tasks.", Chapter: "Filter", Camera: &scene.Camera{Zoom: &scene.Zoom{Locator: scene.Locator{CSS: "#count"}, Scale: 1.6}}},
			AudioPath:     wavPath,
			AudioDuration: audioDur,
			Capture: browser.BeatCapture{
				Index:          1,
				ActualDuration: audioDur,
				Frames: []browser.Frame{
					{Path: frame1, Timestamp: 0},
					{Path: frame2, Timestamp: 0.4},
				},
				ZoomRect: &browser.Rect{X: 300, Y: 700, W: 220, H: 40},
			},
			CameraOverlayPath: overlayPNG,
		},
	}

	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()

	res1, err := Render(ctx, inputs, Options{OutDir: outDir, CacheDir: cacheDir, Title: "Saved Views"})
	if err != nil {
		t.Fatalf("Render 1 failed: %v", err)
	}
	if res1.CachedBeats != 0 {
		t.Fatalf("expected 0 cached beats on first run, got %d", res1.CachedBeats)
	}

	info, err := ff.Probe(res1.VideoPath)
	if err != nil {
		t.Fatalf("Probe rendered MP4 failed: %v", err)
	}
	if info.Video == nil || info.Video.Codec != "avc1" || info.Video.Width != 1920 || info.Video.Height != 1080 {
		t.Fatalf("unexpected video track: %+v", info.Video)
	}
	if int64(info.Video.Frames) != res1.Timeline.TotalFrames {
		t.Fatalf("rendered video frames = %d, want exact timeline TotalFrames = %d", info.Video.Frames, res1.Timeline.TotalFrames)
	}
	if !info.Video.IsSquarePixels() {
		t.Fatalf("expected SAR 1:1, got %d:%d", info.Video.SARNum, info.Video.SARDen)
	}
	if !info.Video.IsBT709() {
		t.Fatalf("expected BT.709 color, got %+v", info.Video)
	}
	if info.Audio == nil || info.Audio.Codec != "mp4a" {
		t.Fatalf("expected AAC audio track, got %+v", info.Audio)
	}
	if len(info.Chapters) != 2 || info.Chapters[0].Title != "Intro" || info.Chapters[1].Title != "Filter" {
		t.Fatalf("unexpected chapters: %+v", info.Chapters)
	}

	res2, err := Render(ctx, inputs, Options{OutDir: outDir, CacheDir: cacheDir, Title: "Saved Views"})
	if err != nil {
		t.Fatalf("Render 2 failed: %v", err)
	}
	if res2.CachedBeats != 2 {
		t.Fatalf("expected 2 cached beats on second run, got %d", res2.CachedBeats)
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

// TestRenderPhoneVideo renders the odd-sized frames of a phone at deviceScaleFactor 3 to an
// even-sized video, and zooms to a target given in CSS pixels of the page.
func TestRenderPhoneVideo(t *testing.T) {
	dir := t.TempDir()
	vp := scene.Viewport{Width: 393, Height: 659, DeviceScaleFactor: 3, IsMobile: true, HasTouch: true}

	// A red square at CSS (100, 100)-(200, 200) of the page is at (300, 300)-(600, 600) of the frame.
	img := image.NewRGBA(image.Rect(0, 0, 1179, 1977))
	for y := range 1977 {
		for x := range 1179 {
			c := color.RGBA{255, 255, 255, 255}
			if x >= 300 && x < 600 && y >= 300 && y < 600 {
				c = color.RGBA{230, 20, 20, 255}
			}
			img.SetRGBA(x, y, c)
		}
	}
	frame := filepath.Join(dir, "f.jpg")
	f, err := os.Create(frame)
	if err != nil {
		t.Fatal(err)
	}
	if err := jpeg.Encode(f, img, &jpeg.Options{Quality: 95}); err != nil {
		t.Fatal(err)
	}
	_ = f.Close()
	slide := filepath.Join(dir, "slide.png")
	writeSolidPNG(t, slide, 1179, 1977, color.RGBA{18, 32, 28, 255})

	inputs := []BeatInput{
		{Index: 0, Beat: scene.Beat{Card: &scene.Card{Kind: "title", Title: "Phone"}, Duration: &scene.Duration{Duration: 500 * time.Millisecond}}, SlidePath: slide},
		{
			Index: 1,
			Beat:  scene.Beat{Camera: &scene.Camera{Zoom: &scene.Zoom{Locator: scene.Locator{CSS: "#sq"}, Scale: 2}}, Duration: &scene.Duration{Duration: time.Second}},
			Capture: browser.BeatCapture{
				Index: 1, ActualDuration: time.Second,
				Frames:   []browser.Frame{{Path: frame, Timestamp: 0}},
				ZoomRect: &browser.Rect{X: 100, Y: 100, W: 100, H: 100},
			},
		},
	}
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	res, err := Render(ctx, inputs, Options{OutDir: filepath.Join(dir, "out"), CacheDir: filepath.Join(dir, "cache"), Viewport: vp})
	if err != nil {
		t.Fatalf("Render: %v", err)
	}
	info, err := ff.Probe(res.VideoPath)
	if err != nil {
		t.Fatal(err)
	}
	if info.Video == nil || info.Video.Width != 1178 || info.Video.Height != 1976 {
		t.Fatalf("video track %+v, want 1178x1976", info.Video)
	}

	// In the middle of the beat the zoom holds, and the center of the video shows the square.
	still := filepath.Join(dir, "still.png")
	if _, err := ff.Run(ctx, "-y", "-loglevel", "error", "-ss", "1.0", "-i", res.VideoPath, "-frames:v", "1", still); err != nil {
		t.Fatal(err)
	}
	sf, err := os.Open(still)
	if err != nil {
		t.Fatal(err)
	}
	defer sf.Close()
	simg, err := png.Decode(sf)
	if err != nil {
		t.Fatal(err)
	}
	r, g, _, _ := simg.At(589, 988).RGBA()
	if r>>8 < 180 || g>>8 > 90 {
		t.Fatalf("center of the zoomed video is rgb(%d, %d, ...), want the red square", r>>8, g>>8)
	}
}
