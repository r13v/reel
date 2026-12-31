package review

import (
	"context"
	"image"
	"image/color"
	"image/jpeg"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/r13v/reel/internal/media"
	"github.com/r13v/reel/internal/render"
	"github.com/r13v/reel/internal/scene"
)

func TestActionStripShowsBeforeInputAndAfter(t *testing.T) {
	dir := t.TempDir()
	var frames []media.Frame
	for i, c := range []color.RGBA{{220, 0, 0, 255}, {0, 200, 0, 255}, {0, 0, 220, 255}} {
		img := image.NewRGBA(image.Rect(0, 0, 1920, 1080))
		for p := 0; p < len(img.Pix); p += 4 {
			img.Pix[p], img.Pix[p+1], img.Pix[p+2], img.Pix[p+3] = c.R, c.G, c.B, c.A
		}
		path := filepath.Join(dir, string(rune('a'+i))+".jpg")
		f, err := os.Create(path)
		if err != nil {
			t.Fatal(err)
		}
		if err := jpeg.Encode(f, img, nil); err != nil {
			t.Fatal(err)
		}
		if err := f.Close(); err != nil {
			t.Fatal(err)
		}
		frames = append(frames, media.Frame{Path: path, Timestamp: float64(i) * 0.5})
	}
	input := 500 * time.Millisecond
	browserBeat := func(i int) render.BeatInput {
		return render.BeatInput{Index: i, Beat: scene.Beat{Do: []scene.Action{{Key: "a|b"}}}, Capture: media.BeatCapture{
			ActualDuration: 1500 * time.Millisecond, ActionsDoneAt: time.Second, Frames: frames,
			Actions: []media.ActionMark{{Kind: "key", Target: "a|b", Input: input, End: 750 * time.Millisecond}},
		}}
	}
	res, err := render.Render(context.Background(), []render.BeatInput{browserBeat(0), browserBeat(1)},
		render.Options{OutDir: dir, CacheDir: filepath.Join(dir, "cache")})
	if err != nil {
		t.Fatal(err)
	}
	reviewDir := filepath.Join(dir, "review")
	rep, err := Generate(context.Background(), res.VideoPath, res.Timeline, nil, reviewDir)
	if err != nil {
		t.Fatal(err)
	}
	if len(rep.Actions) != 2 || rep.Actions[1].AtSec != 2.05 {
		t.Fatalf("actions = %+v, want two with the second at 2.05s", rep.Actions)
	}
	strip, err := readPNG(filepath.Join(reviewDir, "actions", "beat_01_01_key.png"))
	if err != nil {
		t.Fatal(err)
	}
	b := strip.Bounds()
	for i, want := range "RGB" {
		r, g, bl, _ := strip.At(b.Dx()*(2*i+1)/6, b.Dy()/2).RGBA()
		got := 'R'
		if g > r && g > bl {
			got = 'G'
		} else if bl > r {
			got = 'B'
		}
		if got != want {
			t.Errorf("strip frame %d is %c, want %c", i, got, want)
		}
	}
	md, err := os.ReadFile(filepath.Join(reviewDir, "report.md"))
	if err != nil {
		t.Fatal(err)
	}
	if want := "| 1 | 2.05s | key a\\|b | `actions/beat_01_01_key.png` |"; !strings.Contains(string(md), want) {
		t.Errorf("report.md has no row %q:\n%s", want, md)
	}
	if err := Clean(reviewDir); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(reviewDir); !os.IsNotExist(err) {
		t.Errorf("Clean left %s: %v", reviewDir, err)
	}
}
