package browser

import (
	"testing"

	"github.com/chromedp/chromedp"

	"github.com/r13v/reel/internal/scene"
)

func TestCursorShapeFollowsTheElement(t *testing.T) {
	ctx, sess, base := openPagesSession(t, map[string]string{"/": `<!doctype html>
<style>body > * { display: block; width: 200px; height: 40px; margin: 10px; } #custom { cursor: url(/x.png), pointer; }
.arrow, .hand, .text { display: none !important; }</style>
<a href="#x">Link</a><input><p>Plain</p><div id="custom"></div><div id="host"></div>
<div><dialog id="dlg"><form method="dialog"><input id="view"></form></dialog></div>
<script>host.attachShadow({mode: 'open'}).innerHTML = '<button style="cursor:pointer">In</button>';
window.rings = 0; __demoOverlay.addEventListener('animationstart', () => { rings++; });
addEventListener('mousedown', () => { window.squash = __demoOverlay.querySelector('#__cur svg').getAnimations().length; });</script>`})
	if err := sess.Navigate(ctx, base); err != nil {
		t.Fatal(err)
	}
	callCtx, cancel := sess.bindContext(ctx)
	defer cancel()
	eval := func(js string) string {
		t.Helper()
		got, err := chromedp.Run(callCtx, chromedp.Evaluate[string](js))
		if err != nil {
			t.Fatal(err)
		}
		return got
	}
	for _, tc := range []struct {
		loc  scene.Locator
		want string
	}{
		{scene.Locator{CSS: "a"}, "hand"},
		{scene.Locator{CSS: "input"}, "text"},
		{scene.Locator{CSS: "p"}, "arrow"},
		{scene.Locator{CSS: "#custom"}, "hand"},
		{scene.Locator{CSS: "p"}, "arrow"},
		{scene.Locator{Text: "In"}, "hand"},
	} {
		if err := runActions(ctx, sess, scene.Action{Hover: &scene.PointerAction{Locator: tc.loc}}); err != nil {
			t.Fatal(err)
		}
		shown := eval(`[...__demoOverlay.querySelectorAll('#__cur g')].filter((g) => getComputedStyle(g).display !== 'none').map((g) => g.getAttribute('class')).join()`)
		if shown != tc.want {
			t.Errorf("cursor over %s = %q, want %q", formatLocator(tc.loc), shown, tc.want)
		}
	}
	if err := runActions(ctx, sess, scene.Action{JS: "dlg.showModal()"},
		scene.Action{Hover: &scene.PointerAction{Locator: scene.Locator{CSS: "#view"}}}, scene.Action{Key: "Enter"},
		scene.Action{Wait: &scene.WaitAction{JS: "!dlg.open"}}); err != nil {
		t.Fatal(err)
	}
	if got := eval(`__demoOverlay.getElementById('__cur').dataset.shape`); got != "arrow" {
		t.Errorf("cursor after its dialog closed = %q, want an arrow", got)
	}
	if err := runActions(ctx, sess, click("In"), scene.Action{Move: &scene.MoveAction{X: f64(900), Y: f64(500)}}); err != nil {
		t.Fatal(err)
	}
	if got := eval(`String(window.rings)`); got != "1" {
		t.Errorf("the click ring played %s times, want once also when the cursor moves on", got)
	}
	if got := eval(`String(window.squash)`); got != "1" {
		t.Errorf("cursor animations at mousedown = %s, want 1", got)
	}
}
