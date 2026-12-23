package browser

import (
	"context"
	"math"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/r13v/reel/internal/media"
	"github.com/r13v/reel/internal/scene"
)

const (
	headerPage = `<!doctype html><style>
body { margin: 0; height: 6000px; }
div { position: absolute; left: 100px; width: 300px; height: 100px; }
#header { position: fixed; left: 0; top: 0; width: 100%; height: 120px; z-index: 1; }
</style><div id="header"></div><div id="low" style="top:2000px"></div><div id="high" style="top:1400px"></div>
<div id="cut" style="top:300px; left:-20px"></div>`
	scrollerPage = `<!doctype html><style>
#box { position: absolute; top: 200px; width: 400px; height: 300px; overflow: auto; }
#box div { position: absolute; width: 300px; height: 100px; }
</style><div id="box"><div id="a" style="top:0"></div><div id="b" style="top:150px"></div><div id="c" style="top:900px"></div></div>`
	tallsPage    = `<!doctype html><body style="margin:0"><div id="t1" style="height:2000px; margin-bottom:50px"></div><div id="t2" style="height:2000px"></div>`
	rerenderPage = `<!doctype html><body style="margin:0; height:6000px">
<div id="one" style="position:absolute; top:1500px; width:300px; height:100px"></div>
<div id="two" style="position:absolute; top:2000px; width:300px; height:100px"></div>
<script>addEventListener('scroll', () => two.replaceWith(two.cloneNode()))</script>`
	widePhonePage = `<!doctype html><meta name="viewport" content="width=device-width, initial-scale=1"><body style="margin:0; height:4000px">
<style>div { position: absolute; width: 100px; height: 100px; }</style>
<div id="a" style="top:100px"></div><div id="b" style="top:1200px"></div><div style="left:800px"></div>`
)

const tallPage = `<!doctype html><style>
body { margin: 0; height: 6000px; }
div, iframe { position: absolute; left: 100px; width: 300px; height: 100px; border: 0; }
</style>
<div id="top" style="top:400px"></div>
<div id="near" style="top:1200px"></div>
<div id="far" style="top:4000px"></div>
<div id="tall" style="top:1500px; height:2400px"></div>
<iframe id="f" style="top:1400px" srcdoc="<button id=in style='position:absolute;top:20px'>In</button>"></iframe>`

func TestBeatRectsMatchTheFinalScroll(t *testing.T) {
	ctx, sess, base := openPagesSession(t, map[string]string{"/": tallPage, "/header": headerPage, "/scroller": scrollerPage, "/rerender": rerenderPage, "/talls": tallsPage})

	css := func(sel string) *scene.Locator { return &scene.Locator{CSS: sel} }
	inFrame := &scene.Locator{Frame: css("#f"), CSS: "#in"}
	for _, tc := range []struct {
		name, path         string
		minY               float64
		highlight, callout *scene.Locator
		wantErr            string
	}{
		{name: "both fit after a scroll", highlight: css("#top"), callout: css("#near")},
		{name: "target in a frame", highlight: css("#near"), callout: inFrame},
		{name: "small target before a tall one", highlight: css("#far"), callout: css("#tall")},
		{name: "one screen is too small", highlight: css("#top"), callout: css("#far"), wantErr: `camera.highlight: {css="#top"} is off screen`},
		{name: "clear of a fixed header", path: "header", highlight: css("#low"), callout: css("#high"), minY: 120},
		{name: "target cut by the page edge", path: "header", highlight: css("#cut"), callout: css("#header")},
		{name: "both fit in a scroller", path: "scroller", highlight: css("#a"), callout: css("#b"), minY: 200},
		{name: "scroller is too small", path: "scroller", highlight: css("#a"), callout: css("#c"), wantErr: "is off screen"},
		{name: "two targets taller than the screen", path: "talls", highlight: css("#t1"), callout: css("#t2")},
		{name: "page replaces a target on scroll", path: "rerender", highlight: css("#one"), callout: css("#two")},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if err := sess.Navigate(ctx, base+"/"+tc.path); err != nil {
				t.Fatal(err)
			}
			var got media.BeatCapture
			err := sess.captureBeatRects(ctx, scene.Beat{
				Camera:  &scene.Camera{Highlight: tc.highlight},
				Callout: &scene.Callout{Text: "x", Target: tc.callout},
			}, &got)
			if tc.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), tc.wantErr) {
					t.Fatalf("got error %v, want %q", err, tc.wantErr)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			for _, r := range []struct {
				loc  *scene.Locator
				rect *media.Rect
			}{{tc.highlight, got.HighlightRect}, {tc.callout, got.CalloutRect}} {
				el, err := sess.Resolve(ctx, *r.loc)
				if err != nil {
					t.Fatal(err)
				}
				if math.Abs(el.Rect.Y-r.rect.Y) > 1 {
					t.Errorf("%s: recorded y=%.0f, on screen y=%.0f", formatLocator(*r.loc), r.rect.Y, el.Rect.Y)
				}
				if r.rect.W == 0 || r.rect.Y >= 1080 || r.rect.Y+r.rect.H <= tc.minY {
					t.Errorf("%s: y=%.0f is outside the view", formatLocator(*r.loc), r.rect.Y)
				}
				sess.Release(el)
			}
		})
	}
}

func TestBeatRectsOnAWidePhonePage(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(widePhonePage))
	}))
	t.Cleanup(srv.Close)
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	t.Cleanup(cancel)
	sess, err := Open(ctx, Options{Headless: true, ProfileDir: filepath.Join(t.TempDir(), "profile"), Viewport: phone})
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	t.Cleanup(func() { _ = sess.Close() })
	if err := sess.Navigate(ctx, srv.URL); err != nil {
		t.Fatal(err)
	}
	err = sess.captureBeatRects(ctx, scene.Beat{
		Camera:  &scene.Camera{Highlight: &scene.Locator{CSS: "#a"}},
		Callout: &scene.Callout{Text: "x", Target: &scene.Locator{CSS: "#b"}},
	}, &media.BeatCapture{})
	if err == nil || !strings.Contains(err.Error(), "is off screen") {
		t.Fatalf("targets 1100px apart on a 659px screen: got %v", err)
	}
}
