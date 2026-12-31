package browser

import (
	"bytes"
	"context"
	"image/png"
	"testing"

	"github.com/chromedp/cdproto/page"

	"github.com/r13v/reel/internal/scene"
)

const topLayerPage = `<!doctype html>
<style>dialog, [popover] { background: #fff; width: 400px; height: 300px; } ::backdrop { background: #fff; }</style>
<button onclick="dlg.showModal()">Dialog</button>
<button onclick="open_.querySelector('dialog').showModal()">Shadow</button>
<button onclick="closed_.querySelector('dialog').showModal()">Closed</button>
<button onclick="pop.showPopover()">Popover</button>
<dialog id="dlg">In dialog</dialog><div id="a"></div><div id="b"></div><div id="pop" popover>In popover</div>
<script>
const open_ = a.attachShadow({mode: 'open'}), closed_ = b.attachShadow({mode: 'closed'});
for (const r of [open_, closed_]) r.innerHTML = '<style>dialog, ::backdrop { background: #fff }</style><dialog>In shadow</dialog>';
addEventListener('keydown', (e) => { if (e.key === 'k') open_.querySelector('dialog').showModal(); });
</script>`

func assertCursorPainted(ctx context.Context, t *testing.T, sess *Session, when string) {
	t.Helper()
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
		t.Errorf("%s: the pixel inside the cursor is light (red %#x), want the cursor on top", when, r)
	}
}

func TestCursorShowsAboveTheTopLayer(t *testing.T) {
	ctx, sess, base := openPagesSession(t, map[string]string{"/": topLayerPage})
	for _, tc := range []struct {
		name string
		act  scene.Action
		open string
	}{
		{"Dialog", click("Dialog"), "dlg.matches(':modal')"},
		{"Shadow", click("Shadow"), "open_.querySelector('dialog').matches(':modal')"},
		{"Closed", click("Closed"), "closed_.querySelector('dialog').matches(':modal')"},
		{"Popover", click("Popover"), "pop.matches(':popover-open')"},
		{"Shadow by key", scene.Action{Key: "k"}, "open_.querySelector('dialog').matches(':modal')"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if err := sess.Navigate(ctx, base); err != nil {
				t.Fatal(err)
			}
			if err := runActions(ctx, sess, scene.Action{Move: &scene.MoveAction{X: f64(300), Y: f64(700)}}, tc.act, scene.Action{Wait: &scene.WaitAction{JS: tc.open}}); err != nil {
				t.Fatal(err)
			}
			assertCursorPainted(ctx, t, sess, "with the dialog open")
		})
	}
}

func TestOverlayIsHiddenFromThePage(t *testing.T) {
	ctx, sess, base := openPagesSession(t, map[string]string{"/": `<!doctype html>
<style>body { background: #fff; margin: 300px; } [popover], html > div { opacity: 0; transform: translateX(30px); display: none; }</style>
<button onclick="this.textContent = 'done'">Enter</button><div popover style="display:block">Tip</div>`})
	if err := sess.Navigate(ctx, base); err != nil {
		t.Fatal(err)
	}
	if err := runActions(
		ctx, sess,
		scene.Action{Key: "Enter"},
		scene.Action{Expect: &scene.ExpectAction{Locator: scene.Locator{CSS: "[popover]"}}},
		scene.Action{Wait: &scene.WaitAction{JS: "!document.querySelector(':popover-open')"}},
		scene.Action{Click: &scene.PointerAction{Locator: scene.Locator{Text: "Enter"}}},
		scene.Action{Expect: &scene.ExpectAction{Locator: scene.Locator{Text: "done"}}},
		scene.Action{Move: &scene.MoveAction{X: f64(700), Y: f64(100)}},
	); err != nil {
		t.Fatal(err)
	}
	assertCursorPainted(ctx, t, sess, "with page CSS for popovers")
}
