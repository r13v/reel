package browser

import (
	"strings"
	"testing"

	"github.com/r13v/reel/internal/scene"
)

// inputPages repeat surfaces of real apps: a chart canvas that reads click offsets and wheel
// zoom, a pan-able map, an HTML5 sortable list, controlled inputs that
// ignore script-set values, and custom switches.
var inputPages = map[string]string{
	"/canvas": `<!doctype html><html><body style="margin:0"><div id="out">-</div>
		<canvas id="c" width="400" height="200" style="position:absolute;left:100px;top:100px;background:#eee"></canvas>
		<script>
			const c = document.getElementById("c"), out = (v) => { document.getElementById("out").textContent = v; };
			let wx = 0, wy = 0, down = null;
			c.addEventListener("contextmenu", (e) => e.preventDefault());
			c.addEventListener("mousedown", (e) => {
				down = [e.offsetX, e.offsetY];
				out("down " + Math.round(e.offsetX) + "," + Math.round(e.offsetY) + " b" + e.button +
					(e.shiftKey ? " shift" : "") + (e.metaKey ? " meta" : ""));
			});
			c.addEventListener("mouseup", (e) => {
				const dx = Math.round(e.offsetX - down[0]), dy = Math.round(e.offsetY - down[1]);
				if (dx || dy) out("pan " + dx + "," + dy);
			});
			c.addEventListener("wheel", (e) => { e.preventDefault(); wx += e.deltaX; wy += e.deltaY; out("wheel " + Math.round(wx) + "," + Math.round(wy)); }, { passive: false });
		</script>
	</body></html>`,
	"/frame-canvas": `<!doctype html><html><body style="margin:0"><div id="out">-</div>
		<iframe id="f" style="position:absolute;left:50px;top:60px;border:0" srcdoc="<canvas id=c width=200 height=100 style='background:#ddd'></canvas><script>c.onmousedown = (e) => { parent.document.getElementById('out').textContent = 'in frame ' + e.offsetX + ',' + e.offsetY; };</script>"></iframe>
	</body></html>`,
	"/dnd": `<!doctype html><html><body style="margin:0"><div id="out">-</div>
		<ul id="list">
			<li draggable="true">A</li><li draggable="true">B</li><li draggable="true">C</li>
		</ul>
		<div id="far" style="position:absolute;top:3000px;width:200px;height:80px;background:#cde">Drop here</div>
		<script>
			const list = document.getElementById("list"), out = (v) => { document.getElementById("out").textContent = v; };
			let dragged = null;
			for (const li of list.children) {
				li.addEventListener("dragstart", (e) => { dragged = li; e.dataTransfer.setData("text/plain", li.textContent); });
				li.addEventListener("dragover", (e) => e.preventDefault());
				li.addEventListener("drop", (e) => {
					e.preventDefault();
					li.after(dragged);
					out([...list.children].map((n) => n.textContent).join(","));
				});
			}
			const far = document.getElementById("far");
			far.addEventListener("dragover", (e) => e.preventDefault());
			far.addEventListener("drop", (e) => { e.preventDefault(); out("far " + e.dataTransfer.getData("text/plain")); });
		</script>
	</body></html>`,
	// Like OpenStreetMap: a nonce in style-src makes Chrome ignore unsafe-inline.
	"/csp": `<!doctype html><html><head><meta http-equiv="Content-Security-Policy" content="style-src 'unsafe-inline' 'nonce-abc'"></head><body>CSP</body></html>`,
	"/fields": `<!doctype html><html><body><div id="out">-</div><div id="clicks">0</div>
		<input id="ctl" value="old text">
		<div id="ed" contenteditable="true" style="width:300px;min-height:20px;border:1px solid">old note</div>
		<label><input type="checkbox" id="cb"> Remember me</label>
		<button role="switch" aria-checked="false" id="sw">Wi-Fi</button>
		<label><input type="radio" name="plan"> Free</label>
		<label><input type="radio" name="plan"> Pro</label>
		<button id="plain">Plain</button>
		<label><input type="checkbox" checked disabled> Locked</label>
		<script>
			const out = (v) => { document.getElementById("out").textContent = v; };
			// Like React, the input ignores values that a script sets: only native edits change it.
			const ctl = document.getElementById("ctl");
			Object.defineProperty(ctl, "value", {
				get() { return Object.getOwnPropertyDescriptor(HTMLInputElement.prototype, "value").get.call(this); },
				set() {},
			});
			ctl.addEventListener("input", () => out(ctl.value));
			const ed = document.getElementById("ed");
			ed.addEventListener("input", () => out(ed.textContent));
			let clicks = 0;
			document.addEventListener("click", (e) => {
				if (e.target.closest("label, #sw") && e.target.localName !== "input") document.getElementById("clicks").textContent = String(++clicks);
			});
			const sw = document.getElementById("sw");
			sw.addEventListener("click", () => sw.setAttribute("aria-checked", String(sw.getAttribute("aria-checked") !== "true")));
		</script>
	</body></html>`,
}

func f64(v float64) *float64 { return &v }

func TestInputs(t *testing.T) {
	ctx, sess, base := openPagesSession(t, inputPages)
	canvas := scene.Locator{CSS: "#c"}
	ctl, ed := scene.Locator{CSS: "#ctl"}, scene.Locator{CSS: "#ed"}
	remember, wifi := scene.Locator{Text: "Remember me"}, scene.Locator{Role: "switch", Name: "Wi-Fi"}
	checked := func(css string, want bool) scene.Action {
		return scene.Action{Expect: &scene.ExpectAction{Locator: scene.Locator{CSS: css}, Hidden: !want}}
	}
	for _, tc := range []struct {
		name, page string
		actions    []scene.Action
	}{
		{"position, button, and modifiers on a canvas", "/canvas", []scene.Action{
			{Click: &scene.PointerAction{Locator: canvas, Position: &scene.Position{X: f64(40), Y: f64(50)}}},
			expectOut("down 40,50 b0"),
			{Click: &scene.PointerAction{
				Locator: canvas, Position: &scene.Position{RX: f64(0.75), RY: f64(0.5)},
				Button: "right", Modifiers: []string{"Shift", "Cmd"},
			}},
			expectOut("down 300,100 b2 shift meta"),
		}},
		{"position inside a frame", "/frame-canvas", []scene.Action{
			{Click: &scene.PointerAction{Locator: scene.Locator{Frame: &scene.Locator{CSS: "#f"}, CSS: "canvas"}, Position: &scene.Position{X: f64(30), Y: f64(40)}}},
			expectOut("in frame 30,40"),
		}},
		{"wheel over a canvas", "/canvas", []scene.Action{
			{Wheel: &scene.WheelAction{Locator: canvas, DY: -360}},
			expectOut("wheel 0,-360"),
			{Wheel: &scene.WheelAction{DY: 120}},
			expectOut("wheel 0,-240"),
			{Wheel: &scene.WheelAction{DX: 100}},
			expectOut("wheel 100,-240"),
		}},
		{"drag by an offset pans a canvas", "/canvas", []scene.Action{
			{Drag: &scene.DragAction{From: canvas, Position: &scene.Position{X: f64(20), Y: f64(20)}, DX: 200, DY: 60}},
			expectOut("pan 200,60"),
		}},
		{"HTML5 drag and drop reorders a list", "/dnd", []scene.Action{
			{Drag: &scene.DragAction{From: scene.Locator{Text: "A"}, To: &scene.Locator{Text: "C"}}},
			expectOut("B,C,A"),
		}},
		{"drag to a target below the viewport", "/dnd", []scene.Action{
			{Drag: &scene.DragAction{From: scene.Locator{Text: "B"}, To: &scene.Locator{CSS: "#far"}}},
			expectOut("far B"),
		}},
		{"clear and fill a controlled input", "/fields", []scene.Action{
			{Type: &scene.TypeAction{Into: ctl, Text: "new", Clear: true}},
			expectOut("new"),
			{Fill: &scene.FillAction{Into: ctl, Text: `{"query": "open"}`}},
			expectOut(`{"query": "open"}`),
		}},
		{"clear and fill contenteditable", "/fields", []scene.Action{
			{Type: &scene.TypeAction{Into: ed, Text: "typed", Clear: true}},
			expectOut("typed"),
			{Fill: &scene.FillAction{Into: ed, Text: "filled"}},
			expectOut("filled"),
		}},
		{"check and uncheck are idempotent", "/fields", []scene.Action{
			{Check: &remember},
			{Check: &remember},
			checked("#cb:checked", true),
			{Check: &wifi},
			{Check: &wifi},
			checked("#sw[aria-checked=true]", true),
			{Uncheck: &remember},
			{Uncheck: &remember},
			checked("#cb:checked", false),
			{Uncheck: &wifi},
			{Uncheck: &wifi},
			checked("#sw[aria-checked=true]", false),
			{Expect: &scene.ExpectAction{Locator: scene.Locator{CSS: "#clicks"}, Value: new("4")}},
			{Check: &scene.Locator{Text: "Pro"}},
			{Check: &scene.Locator{Text: "Pro"}},
			{Expect: &scene.ExpectAction{Locator: scene.Locator{CSS: "#clicks"}, Value: new("5")}},
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if err := sess.Navigate(ctx, base+tc.page); err != nil {
				t.Fatal(err)
			}
			if err := runActions(ctx, sess, tc.actions...); err != nil {
				t.Fatal(err)
			}
		})
	}

	t.Run("overlay is styled under a strict page CSP", func(t *testing.T) {
		if err := sess.Navigate(ctx, base+"/csp"); err != nil {
			t.Fatal(err)
		}
	})

	for _, tc := range []struct {
		name, page string
		action     scene.Action
		want       string
	}{
		{"drag end outside the viewport", "/canvas", scene.Action{Drag: &scene.DragAction{From: canvas, DY: -500}}, "outside the 1920x1080 viewport"},
		{"uncheck a disabled checkbox", "/fields", scene.Action{Uncheck: &scene.Locator{Text: "Locked"}}, "is disabled"},
		{"check on a plain button", "/fields", scene.Action{Check: &scene.Locator{CSS: "#plain"}}, "is not a checkbox, a radio button, or a switch"},
		{"uncheck a radio button", "/fields", scene.Action{Uncheck: &scene.Locator{Text: "Free"}}, "is a radio button"},
		{"js exception that is not an Error", "/canvas", scene.Action{JS: `throw "no map"`}, "js exception: no map"},
		{"js exception text", "/canvas", scene.Action{JS: `throw new Error("no zoom")`}, "js exception: Error: no zoom"},
		{"position outside the element", "/canvas", scene.Action{Click: &scene.PointerAction{Locator: canvas, Position: &scene.Position{X: f64(400), Y: f64(10)}}}, "position is outside the element"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if err := sess.Navigate(ctx, base+tc.page); err != nil {
				t.Fatal(err)
			}
			err := runActions(ctx, sess, tc.action)
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("got %v, want an error with %q", err, tc.want)
			}
		})
	}
}
