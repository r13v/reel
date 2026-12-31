package browser

import (
	"bytes"
	"image/png"
	"testing"

	"github.com/chromedp/cdproto/page"

	"github.com/r13v/reel/internal/scene"
)

func TestCursorShowsAboveTheTopLayer(t *testing.T) {
	ctx, sess, base := openPagesSession(t, map[string]string{"/": `<!doctype html>
<style>dialog, [popover] { background: #fff; width: 400px; height: 300px; } ::backdrop { background: #fff; }</style>
<button onclick="dlg.showModal()">Dialog</button>
<button onclick="host.shadowRoot.querySelector('dialog').showModal()">Shadow</button>
<button onclick="pop.showPopover()">Popover</button>
<dialog id="dlg"><p>In dialog</p></dialog><div id="host"></div><div id="pop" popover><p>In popover</p></div>
<script>host.attachShadow({mode: 'open'}).innerHTML = '<dialog style="background:#fff;width:400px"><p>In shadow</p></dialog>';</script>`})
	for _, tc := range []struct{ button, text, open string }{
		{"Dialog", "In dialog", "dlg.matches(':modal')"},
		{"Shadow", "In shadow", "host.shadowRoot.querySelector('dialog').matches(':modal')"},
		{"Popover", "In popover", "pop.matches(':popover-open')"},
	} {
		t.Run(tc.button, func(t *testing.T) {
			if err := sess.Navigate(ctx, base); err != nil {
				t.Fatal(err)
			}
			if err := runActions(ctx, sess, click(tc.button), scene.Action{Wait: &scene.WaitAction{JS: tc.open}}, scene.Action{Hover: &scene.PointerAction{Locator: scene.Locator{Text: tc.text}, Position: at(150, 5)}}); err != nil {
				t.Fatal(err)
			}
			callCtx, cancel := sess.bindContext(ctx)
			defer cancel()
			shot, err := call(callCtx, page.CaptureScreenshot, page.CaptureScreenshotParams{Format: page.CaptureScreenshotFormatPng})
			if err != nil {
				t.Fatal(err)
			}
			img, err := png.Decode(bytes.NewReader(shot.Data))
			if err != nil {
				t.Fatal(err)
			}
			if r, _, _, _ := img.At(int(sess.x)+3, int(sess.y)+9).RGBA(); r > 0x4000 {
				t.Errorf("the pixel inside the cursor is light (red %#x), want the dark cursor on top", r)
			}
		})
	}
}
