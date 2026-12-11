package browser

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/r13v/reel/internal/scene"
)

// locatorPages repeats markup that real apps use: inputs without labels, rows with live
// counters, a flash message with a close button, Web Components, and nested scrolled frames.
var locatorPages = map[string]string{
	"/anchors": `<!doctype html><html><body><div id="out">-</div>
		<input placeholder="Filter tubes" oninput="document.getElementById('out').textContent = this.value">
		<button title="Kick all" onclick="document.getElementById('out').textContent = 'all'">⟳</button>
		<img alt="Company logo" width="40" height="40" style="background:#ccc" onclick="document.getElementById('out').textContent = 'logo'">
		<x-search placeholder="Search"></x-search>
		<label>Note <input oninput="document.getElementById('out').textContent = this.value"></label>
		<script>
			customElements.define("x-search", class extends HTMLElement {
				connectedCallback() {
					const r = this.attachShadow({ mode: "open" });
					r.innerHTML = '<input placeholder="Search">';
					r.querySelector("input").oninput = (e) => { document.getElementById("out").textContent = e.target.value; };
				}
			});
		</script>
	</body></html>`,
	"/table": `<!doctype html><html><body><div id="out">-</div>
		<div id="flash">You logged out of the secure area! <a href="#" class="close">×</a></div>
		<table>
			<tr><td>default</td><td class="n">1</td><td><button>Kick</button></td></tr>
			<tr><td>hotels.beanstalk_jobs</td><td class="n">5</td><td><button>Kick</button></td></tr>
			<tr><td>mail</td><td class="n">3</td><td><button>Kick</button></td></tr>
		</table>
		<script>
			for (const b of document.querySelectorAll("button")) {
				b.onclick = () => { document.getElementById("out").textContent = b.closest("tr").cells[0].textContent; };
			}
			setInterval(() => { for (const n of document.querySelectorAll(".n")) n.textContent = Math.floor(Math.random() * 1000); }, 50);
		</script>
	</body></html>`,
	"/shadow": `<!doctype html><html><body><div id="out">-</div>
		<x-card></x-card>
		<script>
			const out = (v) => { document.getElementById("out").textContent = v; };
			customElements.define("x-inner", class extends HTMLElement {
				connectedCallback() {
					const r = this.attachShadow({ mode: "open" });
					r.innerHTML = '<button data-testid="deep">Deep</button>';
					r.querySelector("button").onclick = () => out("deep");
				}
			});
			customElements.define("x-card", class extends HTMLElement {
				connectedCallback() {
					const r = this.attachShadow({ mode: "open" });
					r.innerHTML = '<button>Inside</button><label for="q">Query</label><input id="q"><x-inner></x-inner>';
					r.querySelector("button").onclick = () => out("inside");
					r.querySelector("input").oninput = (e) => out(e.target.value);
				}
			});
		</script>
	</body></html>`,
	"/frames": `<!doctype html><html><body style="margin:0"><div id="out">-</div>
		<div style="height:300px"></div>
		<iframe id="outer" src="/frame-outer" style="margin-left:150px;width:800px;height:500px;border:7px solid #000;padding:11px"></iframe>
	</body></html>`,
	"/frame-outer": `<!doctype html><html><body style="margin:0">
		<div style="height:900px">Outer frame</div>
		<iframe id="inner" src="/frame-inner" style="margin-left:40px;width:500px;height:300px;border:3px solid #333"></iframe>
	</body></html>`,
	"/frame-inner": `<!doctype html><html><body style="margin:0">
		<div style="height:1200px">Inner frame</div>
		<button onclick="top.document.getElementById('out').textContent = 'paid'">Pay</button>
	</body></html>`,
	"/frame-covered": `<!doctype html><html><body>
		<iframe src="/frame-inner" style="width:600px;height:400px"></iframe>
		<div id="shade" style="position:fixed;inset:0"></div>
	</body></html>`,
	"/order": `<!doctype html><html><body><div id="out">-</div><ul>
		<li><button onclick="document.getElementById('out').textContent = 'a'">A</button></li>
		<li><x-b></x-b></li>
		<li><button onclick="document.getElementById('out').textContent = 'c'">C</button></li>
	</ul><script>
		customElements.define("x-b", class extends HTMLElement {
			connectedCallback() {
				this.attachShadow({ mode: "open" }).innerHTML = "<button>B</button>";
				this.shadowRoot.querySelector("button").onclick = () => { document.getElementById("out").textContent = "b"; };
			}
		});
	</script></body></html>`,
	"/xpath": `<!doctype html><html><body><div id="out">-</div><ul>
		<li><span>Alpha</span> <button onclick="document.getElementById('out').textContent = 'alpha'">Edit</button></li>
		<li><span>Beta</span> <button onclick="document.getElementById('out').textContent = 'beta'">Edit</button></li>
	</ul></body></html>`,
}

func TestLocators(t *testing.T) {
	other := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`<!doctype html><html><body><button>Pay</button></body></html>`))
	}))
	t.Cleanup(other.Close)
	pages := map[string]string{
		"/xorigin": `<!doctype html><html><body><iframe id="pay" src="` + other.URL + `"></iframe></body></html>`,
	}
	for k, v := range locatorPages {
		pages[k] = v
	}
	ctx, sess, base := openPagesSession(t, pages)

	two := 2
	innerFrame := &scene.Locator{Frame: &scene.Locator{CSS: "#outer"}, CSS: "#inner"}
	for _, tc := range []struct {
		name, page string
		actions    []scene.Action
	}{
		{"placeholder, title, and alt", "/anchors", []scene.Action{
			{Type: &scene.TypeAction{Into: scene.Locator{Placeholder: "Filter tubes"}, Text: "hotels"}},
			expectOut("hotels"),
			{Click: &scene.PointerAction{Locator: scene.Locator{Title: "Kick all"}}},
			expectOut("all"),
			{Click: &scene.PointerAction{Locator: scene.Locator{Alt: "/logo/i"}}},
			expectOut("logo"),
			{Type: &scene.TypeAction{Into: scene.Locator{Placeholder: "Search"}, Text: "s1"}},
			expectOut("s1"),
			{Type: &scene.TypeAction{Into: scene.Locator{Role: "textbox", Label: "Note"}, Text: "n1"}},
			expectOut("n1"),
		}},
		{"row with live counters", "/table", []scene.Action{
			{Click: &scene.PointerAction{Locator: scene.Locator{Within: &scene.Locator{CSS: "tr", HasText: "HOTELS.beanstalk_jobs"}, Role: "button", Name: "Kick"}}},
			expectOut("hotels.beanstalk_jobs"),
			{Click: &scene.PointerAction{Locator: scene.Locator{Within: &scene.Locator{CSS: "tr", HasText: `/^mail \d+/`}, Role: "button", Name: "/^Ki/"}}},
			expectOut("mail"),
			{Click: &scene.PointerAction{Locator: scene.Locator{CSS: "button", Within: &scene.Locator{CSS: "tr", Has: &scene.Locator{Text: "default"}}}}},
			expectOut("default"),
			{Click: &scene.PointerAction{Locator: scene.Locator{Role: "button", Name: "Kick", Last: true}}},
			expectOut("mail"),
			{Click: &scene.PointerAction{Locator: scene.Locator{Role: "button", Name: "Kick", First: true}}},
			expectOut("default"),
			{Expect: &scene.ExpectAction{Locator: scene.Locator{Text: "/^You logged out of the secure area!/"}}},
		}},
		{"open shadow DOM", "/shadow", []scene.Action{
			{Click: &scene.PointerAction{Locator: scene.Locator{Role: "button", Name: "Inside"}}},
			expectOut("inside"),
			{Click: &scene.PointerAction{Locator: scene.Locator{Role: "button", Name: "Deep"}}},
			expectOut("deep"),
			{Click: &scene.PointerAction{Locator: scene.Locator{Text: "Deep"}}},
			expectOut("deep"),
			{Type: &scene.TypeAction{Into: scene.Locator{Label: "Query"}, Text: "q1"}},
			expectOut("q1"),
			{Click: &scene.PointerAction{Locator: scene.Locator{TestID: "deep"}}},
			expectOut("deep"),
			{Click: &scene.PointerAction{Locator: scene.Locator{Within: &scene.Locator{CSS: "x-inner"}, CSS: "button"}}},
			expectOut("deep"),
		}},
		{"nested scrolled frames", "/frames", []scene.Action{
			{Click: &scene.PointerAction{Locator: scene.Locator{Frame: innerFrame, Role: "button", Name: "Pay"}}},
			expectOut("paid"),
		}},
		{"document order across shadow trees", "/order", []scene.Action{
			{Click: &scene.PointerAction{Locator: scene.Locator{CSS: "button", Last: true}}},
			expectOut("c"),
			{Click: &scene.PointerAction{Locator: scene.Locator{CSS: "button", Nth: &two}}},
			expectOut("b"),
			{Expect: &scene.ExpectAction{Locator: scene.Locator{CSS: "li", Has: &scene.Locator{Role: "button", Name: "/^B$/"}}}},
		}},
		{"xpath axes", "/xpath", []scene.Action{
			{Click: &scene.PointerAction{Locator: scene.Locator{Within: &scene.Locator{CSS: "li", HasText: "Beta"}, XPath: "//button"}}},
			expectOut("beta"),
			{Click: &scene.PointerAction{Locator: scene.Locator{XPath: "//span[text()='Beta']/following-sibling::button"}}},
			expectOut("beta"),
			{Click: &scene.PointerAction{Locator: scene.Locator{XPath: "//span[text()='Alpha']/../button"}}},
			expectOut("alpha"),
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

	t.Run("frame rect is in the top viewport", func(t *testing.T) {
		checkFrameRect(ctx, t, sess, base, innerFrame)
	})

	t.Run("frame under an overlay", func(t *testing.T) {
		if err := sess.Navigate(ctx, base+"/frame-covered"); err != nil {
			t.Fatal(err)
		}
		err := runActions(ctx, sess, scene.Action{Click: &scene.PointerAction{Locator: scene.Locator{Frame: &scene.Locator{CSS: "iframe"}, Role: "button", Name: "Pay"}}})
		if err == nil || !strings.Contains(err.Error(), "is covered by <div#shade>") {
			t.Fatalf("got %v, want the overlay to cover the button", err)
		}
	})

	for _, tc := range []struct {
		name, page string
		loc        scene.Locator
		want       string
	}{
		{"cross-origin frame", "/xorigin", scene.Locator{Frame: &scene.Locator{CSS: "#pay"}, Role: "button", Name: "Pay"}, "is cross-origin or sandboxed"},
		{"frame that is not an iframe", "/xpath", scene.Locator{Frame: &scene.Locator{CSS: "ul"}, CSS: "button"}, "not an <iframe>"},
		{"has does not match its own root", "/order", scene.Locator{CSS: "li", Has: &scene.Locator{Role: "listitem"}}, "matched 0 visible elements"},
		{"xpath stays inside within", "/xpath", scene.Locator{Within: &scene.Locator{CSS: "li", HasText: "Beta"}, XPath: "(//button)[1]"}, "matched 0 visible elements"},
		{"strict xpath", "/xpath", scene.Locator{XPath: "//button/.."}, "matched 2 visible elements"},
		{"exact text by default", "/table", scene.Locator{Text: "You logged out of the secure area!"}, "matched 0 visible elements"},
		{"invalid regex", "/table", scene.Locator{Text: "/(/"}, "Invalid regular expression"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if err := sess.Navigate(ctx, base+tc.page); err != nil {
				t.Fatal(err)
			}
			err := runActions(ctx, sess, scene.Action{Expect: &scene.ExpectAction{Locator: tc.loc}})
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("got %v, want an error with %q", err, tc.want)
			}
		})
	}
}

// checkFrameRect checks that a button in nested scrolled frames has its rect in the top viewport.
func checkFrameRect(ctx context.Context, t *testing.T, sess *Session, base string, innerFrame *scene.Locator) {
	t.Helper()
	if err := sess.Navigate(ctx, base+"/frames"); err != nil {
		t.Fatal(err)
	}
	el, err := sess.waitActionable(ctx, scene.Locator{Frame: innerFrame, Role: "button", Name: "Pay"}, actionChecks{pointer: true})
	if err != nil {
		t.Fatal(err)
	}
	defer sess.Release(el)
	outer, err := sess.Resolve(ctx, scene.Locator{CSS: "#outer"})
	if err != nil {
		t.Fatal(err)
	}
	defer sess.Release(outer)
	if _, err := sess.RefreshRect(outer); err != nil {
		t.Fatal(err)
	}
	// The button is in the inner frame, which is 40px into the outer frame's content box
	// (7px border and 11px padding), behind a 3px border.
	r, o := el.Rect, outer.Rect
	if got, want := r.X, o.X+7+11+40+3; got != want {
		t.Fatalf("button x = %v, want %v (outer frame at %+v)", got, want, o)
	}
	if r.Y < o.Y || r.Y+r.H > o.Y+o.H || r.Y+r.H > 1080 {
		t.Fatalf("button rect %+v is not inside the visible outer frame %+v", r, o)
	}
	// camera and callout measure their targets with RefreshRect.
	if got, err := sess.RefreshRect(el); err != nil || got != r {
		t.Fatalf("RefreshRect = %+v, %v; want %+v", got, err, r)
	}
}
