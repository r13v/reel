package browser

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/r13v/reel/internal/scene"
)

// reliabilityPages serves one page per scenario of the actionability, dialog, and
// fail-report checks.
var reliabilityPages = map[string]string{
	"/dialogs": `<!doctype html><html><body>
		<button onclick="alert('hi')">Alert</button>
		<button onclick="document.getElementById('out').textContent = confirm('Delete tube?') ? 'confirmed' : 'cancelled'">Confirm</button>
		<button onclick="document.getElementById('out').textContent = prompt('Name?') || 'none'">Prompt</button>
		<div id="out">-</div>
	</body></html>`,
	"/delayed": `<!doctype html><html><body><div id="out">-</div><script>
		setTimeout(() => {
			const b = document.createElement("button");
			b.textContent = "Later";
			b.onclick = () => { document.getElementById("out").textContent = "clicked"; };
			document.body.append(b);
		}, 300);
	</script></body></html>`,
	"/animated": `<!doctype html><html><body><div id="out">-</div>
		<div id="modal" style="position:fixed;left:900px;top:500px;transition:transform 800ms linear;transform:translate(-800px,-400px)">
			<button onclick="document.getElementById('out').textContent = 'clicked'">Save</button>
		</div>
		<script>requestAnimationFrame(() => requestAnimationFrame(() => { document.getElementById("modal").style.transform = "none"; }));</script>
	</body></html>`,
	"/overlay": `<!doctype html><html><body><div id="out">-</div>
		<button onclick="document.getElementById('out').textContent = 'clicked'">Under</button>
		<div id="backdrop" style="position:fixed;inset:0;background:rgba(0,0,0,.3)"></div>
		<script>setTimeout(() => document.getElementById("backdrop").remove(), 800);</script>
	</body></html>`,
	"/broken": `<!doctype html><html><body><h1>Broken</h1><script>
		console.error("render failed:", 42);
		fetch("/api/missing");
		setTimeout(() => { throw new Error("late boom"); }, 0);
	</script></body></html>`,
	"/remount": `<!doctype html><html><body><div id="out">-</div>
		<button id="corner" style="position:fixed;left:0;top:0;width:40px;height:40px" onclick="document.getElementById('out').textContent = 'corner'">C</button>
		<div id="slot" style="position:fixed;left:800px;top:500px"></div>
		<script>
			const make = (remount) => {
				const b = document.createElement("button");
				b.textContent = "Swap";
				b.onclick = () => { document.getElementById("out").textContent = "clicked"; };
				if (remount) b.onmouseenter = () => document.getElementById("slot").replaceChildren(make(false));
				return b;
			};
			document.getElementById("slot").append(make(true));
		</script>
	</body></html>`,
	"/pulse": `<!doctype html><html><head><style>
		@keyframes pulse { from { transform: scale(1); } to { transform: scale(1.08); } }
		button { position: fixed; left: 800px; top: 500px; animation: pulse 400ms ease-in-out infinite alternate; }
	</style></head><body><div id="out">-</div>
		<button onclick="document.getElementById('out').textContent = 'clicked'">Pulse</button>
	</body></html>`,
	"/twodialogs": `<!doctype html><html><body><div id="out">-</div>
		<button onclick="if (confirm('Delete?')) { alert('Deleted'); document.getElementById('out').textContent = 'done'; }">Delete</button>
	</body></html>`,
	"/loadalert": `<!doctype html><html><body><script>alert("Welcome")</script><button>Ok</button></body></html>`,
	"/upload": `<!doctype html><html><body><div id="out">-</div>
		<label id="zone" style="display:block;padding:40px;border:2px dashed">Drop files
			<input type="file" data-testid="hidden-file" style="display:none" onchange="document.getElementById('out').textContent = this.files[0].name">
		</label>
	</body></html>`,
	// A checkbox styled the TodoMVC way: the input is transparent and stays on top.
	"/transparent": `<!doctype html><html><body><div id="out">-</div>
		<div style="position:relative;padding-left:48px;height:40px">
			<input class="toggle" type="checkbox" style="opacity:0;position:absolute;left:0;top:0;width:40px;height:40px;margin:0" onchange="document.getElementById('out').textContent = this.checked">
			<label>buy milk</label>
		</div>
	</body></html>`,
	"/lateform": `<!doctype html><html><body><div id="out">-</div>
		<label for="name">Name</label><input id="name" disabled>
		<div id="late"></div>
		<script>
			let down = "";
			addEventListener("mousedown", (e) => { down = e.target.dataset.testid || ""; });
			addEventListener("mouseup", (e) => { document.getElementById("out").textContent = down + "->" + (e.target.dataset.testid || ""); });
			setTimeout(() => { document.getElementById("name").disabled = false; }, 300);
			setTimeout(() => {
				document.getElementById("late").innerHTML =
					'<label for="status">Status</label><select id="status"><option value="a">A</option><option value="b">B</option></select>' +
					'<div data-testid="from" style="width:80px;height:80px;background:#ccc"></div>' +
					'<div data-testid="to" style="width:80px;height:80px;margin-top:40px;background:#999"></div>';
			}, 300);
		</script>
	</body></html>`,
	"/latealert": `<!doctype html><html><body><button>Ok</button><script>setTimeout(() => alert("Later"), 200)</script></body></html>`,
	"/blocked": `<!doctype html><html><body>
		<button>Covered</button>
		<div id="backdrop" class="modal-bg" style="position:fixed;inset:0"></div>
		<button disabled style="position:fixed;top:300px;left:300px;z-index:1">Off</button>
	</body></html>`,
}

func openReliabilitySession(t *testing.T) (context.Context, *Session, string) {
	t.Helper()
	return openPagesSession(t, reliabilityPages)
}

// openPagesSession opens a headless session and a server of pages, keyed by path.
func openPagesSession(t *testing.T, pages map[string]string) (context.Context, *Session, string) {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, ok := pages[r.URL.Path]
		if !ok {
			http.Error(w, "boom", http.StatusInternalServerError)
			return
		}
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_, _ = w.Write([]byte(body))
	}))
	t.Cleanup(srv.Close)

	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	t.Cleanup(cancel)
	sess, err := Open(ctx, Options{Headless: true, ProfileDir: filepath.Join(t.TempDir(), "profile")})
	if err != nil {
		t.Fatalf("Open headless session failed: %v", err)
	}
	t.Cleanup(func() { _ = sess.Close() })
	return ctx, sess, srv.URL
}

func runActions(ctx context.Context, sess *Session, actions ...scene.Action) error {
	for _, a := range actions {
		if err := sess.RunAction(ctx, a, ActionHooks{}); err != nil {
			return err
		}
	}
	return nil
}

func click(text string) scene.Action {
	return scene.Action{Click: &scene.PointerAction{Locator: scene.Locator{Role: "button", Name: text}}}
}

func expectOut(want string) scene.Action {
	return scene.Action{Expect: &scene.ExpectAction{Locator: scene.Locator{CSS: "#out"}, Value: &want}}
}

func TestDialogs(t *testing.T) {
	ctx, sess, base := openReliabilitySession(t)
	if err := sess.Navigate(ctx, base+"/dialogs"); err != nil {
		t.Fatal(err)
	}

	err := runActions(ctx, sess, click("Alert"))
	if err == nil || !strings.Contains(err.Error(), `unexpected alert dialog: "hi"`) {
		t.Fatalf("unexpected alert: got %v", err)
	}
	err = runActions(ctx, sess, click("Confirm"))
	if err == nil || !strings.Contains(err.Error(), `unexpected confirm dialog: "Delete tube?"`) {
		t.Fatalf("unexpected confirm: got %v", err)
	}
	// The unexpected confirm was dismissed, so the page runs on.
	if err := runActions(ctx, sess, expectOut("cancelled")); err != nil {
		t.Fatal(err)
	}

	text := "confirm-name"
	if err := runActions(ctx, sess,
		scene.Action{Dialog: &scene.DialogAction{Accept: true}},
		click("Confirm"),
		expectOut("confirmed"),
		scene.Action{Dialog: &scene.DialogAction{Accept: true, Text: &text}},
		click("Prompt"),
		expectOut("confirm-name"),
	); err != nil {
		t.Fatal(err)
	}
}

func TestActionability(t *testing.T) {
	ctx, sess, base := openReliabilitySession(t)
	name, status := "Ada", "b"

	for _, tc := range []struct {
		name, page string
		actions    []scene.Action
	}{
		{"late element", "/delayed", []scene.Action{click("Later"), expectOut("clicked")}},
		{"moving element", "/animated", []scene.Action{click("Save"), expectOut("clicked")}},
		{"temporary overlay", "/overlay", []scene.Action{click("Under"), expectOut("clicked")}},
		{"element replaced on hover", "/remount", []scene.Action{click("Swap"), expectOut("clicked")}},
		{"endless pulse in place", "/pulse", []scene.Action{click("Pulse"), expectOut("clicked")}},
		{"transparent control on top of its picture", "/transparent", []scene.Action{
			{Click: &scene.PointerAction{Locator: scene.Locator{CSS: ".toggle"}}},
			expectOut("true"),
		}},
		{"late and disabled form controls", "/lateform", []scene.Action{
			{Type: &scene.TypeAction{Into: scene.Locator{Label: "Name"}, Text: name}},
			{Expect: &scene.ExpectAction{Locator: scene.Locator{Label: "Name"}, Value: &name}},
			{Select: &scene.SelectAction{In: scene.Locator{Label: "Status"}, Value: status}},
			{Expect: &scene.ExpectAction{Locator: scene.Locator{Label: "Status"}, Value: &status}},
			{Drag: &scene.DragAction{From: scene.Locator{TestID: "from"}, To: &scene.Locator{TestID: "to"}}},
			expectOut("from->to"),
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

	t.Run("permanent blockers", func(t *testing.T) {
		if err := sess.Navigate(ctx, base+"/blocked"); err != nil {
			t.Fatal(err)
		}
		err := runActions(ctx, sess, click("Covered"))
		if err == nil || !strings.Contains(err.Error(), "waited 5s") || !strings.Contains(err.Error(), "is covered by <div#backdrop.modal-bg>") {
			t.Fatalf("covered button: got %v", err)
		}
		err = runActions(ctx, sess, click("Off"))
		if err == nil || !strings.Contains(err.Error(), "is disabled") {
			t.Fatalf("disabled button: got %v", err)
		}
	})

	t.Run("invalid selector fails at once", func(t *testing.T) {
		start := time.Now()
		err := runActions(ctx, sess, scene.Action{Click: &scene.PointerAction{Locator: scene.Locator{CSS: "button[[["}}})
		if err == nil || time.Since(start) > 2*time.Second {
			t.Fatalf("invalid CSS must fail without retries, got %v after %s", err, time.Since(start))
		}
	})

	t.Run("expect does not wait", func(t *testing.T) {
		start := time.Now()
		err := runActions(ctx, sess, scene.Action{Expect: &scene.ExpectAction{Locator: scene.Locator{Role: "button", Name: "Missing"}}})
		if err == nil || time.Since(start) > time.Second {
			t.Fatalf("expect must fail at once on a missing element, got %v after %s", err, time.Since(start))
		}
	})
}

func TestFailReport(t *testing.T) {
	ctx, sess, base := openReliabilitySession(t)
	if err := sess.Navigate(ctx, base+"/broken"); err != nil {
		t.Fatal(err)
	}
	if err := runActions(ctx, sess, scene.Action{Wait: &scene.WaitAction{Locator: scene.Locator{Text: "Broken"}}}); err != nil {
		t.Fatal(err)
	}
	// Wait until the fetch and the timer of the page report their errors.
	for deadline := time.Now().Add(5 * time.Second); time.Now().Before(deadline); time.Sleep(50 * time.Millisecond) {
		if console, exceptions, responses := sess.watch.logs(); len(console) > 0 && len(exceptions) > 0 && len(responses) > 0 {
			break
		}
	}
	cause := runActions(ctx, sess, click("Missing"))
	if cause == nil {
		t.Fatal("expected the click on a missing button to fail")
	}

	dir := filepath.Join(t.TempDir(), "fail")
	reportPath, err := sess.WriteFailReport(dir, cause)
	if err != nil {
		t.Fatal(err)
	}
	assert1080pPNG(t, filepath.Join(dir, "screenshot.png"))
	raw, err := os.ReadFile(reportPath)
	if err != nil {
		t.Fatal(err)
	}
	report := string(raw)
	for _, want := range []string{
		`{role="button", name="Missing"} matched 0 visible elements`,
		"- URL: " + base + "/broken",
		"- Screenshot: screenshot.png",
		"render failed: 42",
		"Error: late boom",
		"500 " + base + "/api/missing",
	} {
		if !strings.Contains(report, want) {
			t.Errorf("report.md misses %q:\n%s", want, report)
		}
	}
}

func TestDialogsInScenes(t *testing.T) {
	ctx, sess, base := openReliabilitySession(t)

	twoDialogs := &scene.Scene{URL: base + "/twodialogs", Beats: []scene.Beat{{Do: []scene.Action{
		{Dialog: &scene.DialogAction{Accept: true}},
		{Dialog: &scene.DialogAction{Accept: true}},
		click("Delete"),
		expectOut("done"),
	}}}}
	if err := sess.PreviewScene(ctx, twoDialogs, nil); err != nil {
		t.Fatalf("one action with two dialogs: %v", err)
	}

	unused := &scene.Scene{URL: base + "/twodialogs", Beats: []scene.Beat{{Do: []scene.Action{
		{Dialog: &scene.DialogAction{Accept: true}},
	}}}}
	if err := sess.PreviewScene(ctx, unused, nil); err == nil || !strings.Contains(err.Error(), "beat[0]: dialog action was not used") {
		t.Fatalf("unused dialog action: got %v", err)
	}

	onLoad := &scene.Scene{URL: base + "/loadalert", Beats: []scene.Beat{{Do: []scene.Action{click("Ok")}}}}
	if err := sess.PreviewScene(ctx, onLoad, nil); err == nil || !strings.Contains(err.Error(), `initial navigation: unexpected alert dialog: "Welcome"`) {
		t.Fatalf("alert on the first load: got %v", err)
	}
}

func TestUploadIntoHiddenInput(t *testing.T) {
	ctx, sess, base := openReliabilitySession(t)
	if err := sess.Navigate(ctx, base+"/upload"); err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(t.TempDir(), "report.csv")
	if err := os.WriteFile(file, []byte("a,b\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := runActions(ctx, sess,
		scene.Action{Upload: &scene.UploadAction{Into: scene.Locator{TestID: "hidden-file"}, Files: []string{file}}},
		expectOut("report.csv"),
		scene.Action{Upload: &scene.UploadAction{Into: scene.Locator{Within: &scene.Locator{CSS: "#zone"}, CSS: "input[type=file]"}, Files: []string{file}}},
	); err != nil {
		t.Fatal(err)
	}
	// Other actions still need a visible element.
	if err := runActions(ctx, sess, scene.Action{Hover: &scene.PointerAction{Locator: scene.Locator{TestID: "hidden-file"}}}); err == nil || !strings.Contains(err.Error(), "matched 0 visible elements") {
		t.Fatalf("hover on a hidden input: got %v", err)
	}
}

func TestPreviewChecksWhatRecordChecks(t *testing.T) {
	ctx, sess, base := openReliabilitySession(t)

	slide := &scene.Scene{URL: base + "/latealert", Beats: []scene.Beat{
		{Card: &scene.Card{Kind: "title", Title: "Hi"}, Duration: &scene.Duration{Duration: 800 * time.Millisecond}},
	}}
	if err := sess.PreviewScene(ctx, slide, nil); err == nil || !strings.Contains(err.Error(), `beat[0]: unexpected alert dialog: "Later"`) {
		t.Fatalf("dialog during a slide beat: got %v", err)
	}

	badCallout := &scene.Scene{URL: base + "/upload", Beats: []scene.Beat{{
		Duration: &scene.Duration{Duration: 100 * time.Millisecond},
		Callout:  &scene.Callout{Text: "Here", Target: &scene.Locator{TestID: "nope"}},
	}}}
	if err := sess.PreviewScene(ctx, badCallout, nil); err == nil || !strings.Contains(err.Error(), "beat[0]: callout.target: waited 5s") {
		t.Fatalf("missing callout target: got %v", err)
	}
}
