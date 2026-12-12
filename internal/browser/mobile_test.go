package browser

import (
	"bytes"
	"context"
	"encoding/json"
	"image"
	"image/jpeg"
	"image/png"
	"math"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/chromedp/cdproto/page"
	"github.com/chromedp/chromedp"

	"github.com/r13v/reel/internal/scene"
)

// phonePage has a layout for narrow screens, a button that counts clicks and double clicks, and
// a carousel that moves only on touch events.
const phonePage = `<!doctype html><meta name="viewport" content="width=device-width,initial-scale=1">
<style>
  body { margin: 0; font: 16px sans-serif; }
  #layout::after { content: "desktop"; }
  @media (max-width: 600px) { #layout::after { content: "phone"; } }
  #viewport { position: fixed; inset: 0; }
  #track { display: flex; width: 300vw; transition: none; }
  #track > div { width: 100vw; height: 200px; }
</style>
<div id="layout"></div>
<button id="b" style="width: 200px; height: 60px">Tap</button>
<div id="taps">0</div><div id="dbl">0</div><div id="pos">0</div>
<div id="carousel" style="overflow: hidden; touch-action: none">
  <div id="track"><div style="background:#e33"></div><div style="background:#3e3"></div><div style="background:#33e"></div></div>
</div>
<a href="/phone" target="_blank">Open</a> <a href="/closer" target="_blank">Sign in</a>
<iframe srcdoc="<button id=fb onclick='this.textContent=&quot;tapped&quot;'>In frame</button>"></iframe>
<div id="info"></div>
<script>
  const b = document.getElementById('b');
  b.addEventListener('click', () => { taps.textContent = +taps.textContent + 1; });
  b.addEventListener('dblclick', () => { dbl.textContent = +dbl.textContent + 1; });
  let startX = 0, base = 0, dx = 0;
  carousel.addEventListener('touchstart', (e) => { startX = e.touches[0].clientX; });
  carousel.addEventListener('touchmove', (e) => { dx = e.touches[0].clientX - startX; track.style.transform = 'translateX(' + (base + dx) + 'px)'; });
  carousel.addEventListener('touchend', () => { base += dx; dx = 0; pos.textContent = Math.round(base); });
  info.textContent = innerWidth + 'x' + innerHeight + ' dpr=' + devicePixelRatio + ' ' + navigator.userAgent;
</script>`

// widePage has no <meta name="viewport">, so a phone lays it out 980 pixels wide.
const widePage = `<!doctype html><body style="margin:0"><button id="far" style="position:absolute; left:800px; top:100px; width:150px; height:60px"
  onclick="this.textContent='tapped'">Far</button>`

var phone = scene.Viewport{
	Width: 393, Height: 659, DeviceScaleFactor: 3, IsMobile: true, HasTouch: true,
	UserAgent: "Mozilla/5.0 (iPhone; CPU iPhone OS 17_5 like Mac OS X) AppleWebKit/605.1.15 (KHTML, like Gecko) Version/18.2 Mobile/15E148 Safari/604.1",
}

func TestPhoneScene(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/closer" {
			_, _ = w.Write([]byte(`<!doctype html><button onclick="window.close()">Done</button>`))
			return
		}
		if r.URL.Path == "/wide" {
			_, _ = w.Write([]byte(widePage))
			return
		}
		_, _ = w.Write([]byte(phonePage))
	}))
	t.Cleanup(srv.Close)
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	t.Cleanup(cancel)
	sess, err := Open(ctx, Options{Headless: true, ProfileDir: filepath.Join(t.TempDir(), "profile"), Viewport: phone})
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	t.Cleanup(func() { _ = sess.Close() })

	tapped := "tapped"
	sc := &scene.Scene{URL: srv.URL + "/phone", Beats: []scene.Beat{
		{Do: []scene.Action{
			{Click: &scene.PointerAction{Locator: scene.Locator{CSS: "#b"}}},
			expectText("#taps", "1"),
			{DblClick: &scene.PointerAction{Locator: scene.Locator{CSS: "#b"}}},
			expectText("#taps", "3"),
			expectText("#dbl", "1"),
			{Drag: &scene.DragAction{From: scene.Locator{CSS: "#carousel"}, DX: -150}},
			expectText("#pos", "-150"),
			{Click: &scene.PointerAction{Locator: scene.Locator{Frame: &scene.Locator{CSS: "iframe"}, CSS: "#fb"}}},
			{Expect: &scene.ExpectAction{Locator: scene.Locator{Frame: &scene.Locator{CSS: "iframe"}, CSS: "#fb"}, Value: &tapped}},
			// A tab that closes on a tap.
			{Click: &scene.PointerAction{Locator: scene.Locator{Text: "Sign in"}}},
			{Tab: &scene.TabAction{URL: "/closer"}},
			{Click: &scene.PointerAction{Locator: scene.Locator{Text: "Done"}}},
			{Tab: &scene.TabAction{Index: 1}},
		}},
		{Do: []scene.Action{
			{Click: &scene.PointerAction{Locator: scene.Locator{Text: "Open"}}},
			{Tab: &scene.TabAction{Index: 2}},
			{Wait: &scene.WaitAction{JS: "info.textContent.startsWith('393x659 dpr=3 Mozilla/5.0 (iPhone')"}},
			{Click: &scene.PointerAction{Locator: scene.Locator{CSS: "#b"}}},
			expectText("#taps", "1"),
		}},
	}}
	caps, err := sess.RecordScene(ctx, sc, []time.Duration{time.Second, time.Second}, filepath.Join(t.TempDir(), "frames"))
	if err != nil {
		t.Fatalf("RecordScene: %v", err)
	}
	for i, c := range caps {
		if len(c.Frames) < 2 {
			t.Fatalf("beat %d: %d frames", i, len(c.Frames))
		}
		for _, f := range []Frame{c.Frames[0], c.Frames[len(c.Frames)-1]} {
			assertFrameCovers(t, f.Path, 1179, 1977)
		}
	}

	// A page without <meta name="viewport"> is 980 CSS pixels wide, zoomed out to the screen.
	if err := sess.Navigate(ctx, srv.URL+"/wide"); err != nil {
		t.Fatal(err)
	}
	for _, a := range []scene.Action{{Click: &scene.PointerAction{Locator: scene.Locator{CSS: "#far"}}}, {Wait: &scene.WaitAction{JS: "far.textContent === 'tapped'"}}} {
		if err := sess.RunAction(ctx, a, ActionHooks{}); err != nil {
			t.Fatalf("wide page: %v", err)
		}
	}
	var rects BeatCapture
	if err := sess.captureBeatRects(ctx, scene.Beat{Callout: &scene.Callout{Text: "x", Target: &scene.Locator{CSS: "#far"}}}, &rects); err != nil {
		t.Fatal(err)
	}
	if r := rects.CalloutRect; r.X < 250 || r.X+r.W > 393 {
		t.Fatalf("rect of #far on the screen = %+v, want inside 250..393", *r)
	}
	if err := sess.Navigate(ctx, srv.URL+"/phone"); err != nil {
		t.Fatal(err)
	}

	layout, err := chromedp.Run(sess.ctx, chromedp.Evaluate[string](`getComputedStyle(layout, '::after').content`))
	if err != nil || layout != `"phone"` {
		t.Fatalf("media query of the phone = %q, %v", layout, err)
	}

	dir := t.TempDir()
	card := filepath.Join(dir, "card.png")
	if err := sess.RenderCard(ctx, scene.Card{Kind: "title", Title: "Saved Views"}, scene.DefaultTheme(), card); err != nil {
		t.Fatal(err)
	}
	assertImageSize(t, card, 1179, 1977)
	callout := filepath.Join(dir, "callout.png")
	if err := sess.RenderCalloutOverlay(ctx, scene.Callout{Text: "Tap to save"}, &Rect{X: 300, Y: 100, W: 80, H: 40}, scene.DefaultTheme(), callout); err != nil {
		t.Fatal(err)
	}
	assertImageSize(t, callout, 1179, 1977)
}

// assertFrameCovers checks that the frame at path is h high and at least w wide: Chrome makes a
// window at least 500 CSS pixels wide, and the render crops the frame to the video.
func assertFrameCovers(t *testing.T, path string, w, h int) {
	t.Helper()
	f, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	cfg, err := jpeg.DecodeConfig(f)
	if err != nil || cfg.Width < w || cfg.Height != h {
		t.Fatalf("frame %s is %dx%d (%v), want at least %d wide and %d high", path, cfg.Width, cfg.Height, err, w, h)
	}
}

func assertImageSize(t *testing.T, path string, w, h int) {
	t.Helper()
	f, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	decode := jpeg.DecodeConfig
	if strings.HasSuffix(path, ".png") {
		decode = png.DecodeConfig
	}
	cfg, err := decode(f)
	if err != nil {
		t.Fatalf("decode %s: %v", path, err)
	}
	if cfg.Width != w || cfg.Height != h {
		t.Fatalf("%s is %dx%d, want %dx%d", path, cfg.Width, cfg.Height, w, h)
	}
}

// TestNarrowViewport records a viewport narrower than the narrowest Chrome window (500): the
// frames are wider than the video, and the page fills their top-left corner.
func TestNarrowViewport(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(phonePage))
	}))
	t.Cleanup(srv.Close)
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	t.Cleanup(cancel)
	vp := scene.Viewport{Width: 320, Height: 640, DeviceScaleFactor: 1, IsMobile: true, HasTouch: true}
	sess, err := Open(ctx, Options{Headless: true, ProfileDir: filepath.Join(t.TempDir(), "profile"), Viewport: vp})
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	t.Cleanup(func() { _ = sess.Close() })
	sc := &scene.Scene{URL: srv.URL, Beats: []scene.Beat{{Do: []scene.Action{
		{Click: &scene.PointerAction{Locator: scene.Locator{CSS: "#b"}}},
		expectText("#taps", "1"),
	}}}}
	caps, err := sess.RecordScene(ctx, sc, []time.Duration{500 * time.Millisecond}, filepath.Join(t.TempDir(), "frames"))
	if err != nil {
		t.Fatalf("RecordScene: %v", err)
	}
	assertFrameCovers(t, caps[0].Frames[len(caps[0].Frames)-1].Path, 320, 640)
	if w, err := chromedp.Run(sess.ctx, chromedp.Evaluate[float64](`innerWidth`)); err != nil || w != 320 {
		t.Fatalf("innerWidth = %v (%v), want 320", w, err)
	}
}

// TestCardCoversVideo checks that a card of each device has at least the pixels of the video,
// which the render crops from the card.
func TestCardCoversVideo(t *testing.T) {
	data, err := os.ReadFile("../scene/devices.json")
	if err != nil {
		t.Fatal(err)
	}
	var devices map[string]json.RawMessage
	if err := json.Unmarshal(data, &devices); err != nil {
		t.Fatal(err)
	}
	for name := range devices {
		sc := scene.Scene{Emulation: scene.Emulation{Device: name}}
		vp, err := sc.Viewport()
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		m := newScreen(vp, 1).cardMetrics()
		w := int(math.Round(float64(m.Width) * m.DeviceScaleFactor))
		h := int(math.Round(float64(m.Height) * m.DeviceScaleFactor))
		if vw, vh := vp.VideoSize(); w < vw || h < vh {
			t.Errorf("%s: card is %dx%d, video is %dx%d", name, w, h, vw, vh)
		}
	}
}

// TestScaledFrame feeds the recorder frames of a 500x640 window with a 320x640 viewport. Chrome on
// the macOS runner sometimes scales a frame down to 320x410: the recorder drops it. A frame of the
// size in its metadata stays, even when it is smaller than the video, so that checkFrame fails it.
func TestScaledFrame(t *testing.T) {
	frame := func(w, h int, devW, devH float64) page.EventScreencastFrame {
		var b bytes.Buffer
		if err := jpeg.Encode(&b, image.NewRGBA(image.Rect(0, 0, w, h)), nil); err != nil {
			t.Fatal(err)
		}
		return page.EventScreencastFrame{Data: b.Bytes(), Metadata: &page.ScreencastFrameMetadata{DeviceWidth: devW, DeviceHeight: devH}}
	}
	record := func(frames ...page.EventScreencastFrame) *screencastRecorder {
		r := &screencastRecorder{
			sess:      &Session{screen: newScreen(scene.Viewport{Width: 320, Height: 640, DeviceScaleFactor: 1}, 1)},
			framesDir: t.TempDir(),
			results:   make([]BeatCapture, 1),
			evDone:    make(chan struct{}),
		}
		ctx, cancel := context.WithCancel(context.Background())
		cancel() // The acks fail at once; the test does not check writeErr, which gets their errors.
		r.eventLoop(ctx, func(yield func(page.EventScreencastFrame, error) bool) {
			for _, f := range frames {
				if !yield(f, nil) {
					return
				}
			}
		})
		r.writeWG.Wait()
		return r
	}

	full, scaled := frame(500, 640, 500, 640), frame(320, 410, 500, 640)
	r := record(full, scaled, full)
	if n := len(r.results[0].Frames); n != 2 || r.scaledFrames != 1 {
		t.Fatalf("a scaled frame between full ones: %d frames, %d scaled, want 2 frames, 1 scaled", n, r.scaledFrames)
	}
	r = record(frame(320, 410, 320, 410))
	if n := len(r.results[0].Frames); n != 1 || r.scaledFrames != 0 {
		t.Fatalf("a small frame of its metadata size: %d frames, %d scaled, want 1 frame, 0 scaled", n, r.scaledFrames)
	}
}
