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

// The kitchen-sink fixture in testdata/kitchensink repeats the mechanics of real web apps
// in vanilla JS: portals, controlled widgets, rerenders, sticky bars, canvas hit-testing,
// pointer drags, SPA routing, and token auth. Each test opens one route in its own session.

// openKitchenSink serves the fixture: /<route> and /<route>/... serve <route>.html, and
// /api/login and /api/data repeat a token login.
func openKitchenSink(t *testing.T) (context.Context, *Session, string) {
	t.Helper()
	mux := http.NewServeMux()
	mux.HandleFunc("POST /api/login", func(w http.ResponseWriter, r *http.Request) {
		if r.FormValue("password") != "secret" {
			http.Error(w, "bad password", http.StatusUnauthorized)
			return
		}
		_, _ = w.Write([]byte("t0k-" + r.FormValue("user")))
	})
	mux.HandleFunc("GET /api/data", func(w http.ResponseWriter, r *http.Request) {
		time.Sleep(300 * time.Millisecond)
		if r.Header.Get("Authorization") != "Bearer t0k-ann" {
			http.Error(w, "no token", http.StatusUnauthorized)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`["invoice 1", "invoice 2"]`))
	})
	mux.HandleFunc("GET /", func(w http.ResponseWriter, r *http.Request) {
		route, _, _ := strings.Cut(strings.TrimPrefix(r.URL.Path, "/"), "/")
		http.ServeFile(w, r, filepath.Join("testdata", "kitchensink", route+".html"))
	})
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	ctx, sess := openEnvSession(t, nil)
	return ctx, sess, srv.URL
}

type kitchenCase struct {
	name    string
	actions []scene.Action
}

// runKitchenCases opens page before each case and runs its actions.
func runKitchenCases(ctx context.Context, t *testing.T, sess *Session, page string, cases []kitchenCase) {
	t.Helper()
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if err := sess.Navigate(ctx, page); err != nil {
				t.Fatal(err)
			}
			if err := runActions(ctx, sess, tc.actions...); err != nil {
				t.Fatal(err)
			}
		})
	}
}

func at(x, y float64) *scene.Position { return &scene.Position{X: f64(x), Y: f64(y)} }

func TestKitchenSinkForms(t *testing.T) {
	ctx, sess, base := openKitchenSink(t)
	beta := &scene.Locator{CSS: "tr", HasText: "Beta"}
	runKitchenCases(ctx, t, sess, base+"/forms", []kitchenCase{
		{"close a flash message by its × link", []scene.Action{
			{Click: &scene.PointerAction{Locator: scene.Locator{Text: "×"}}},
			{Expect: &scene.ExpectAction{Locator: scene.Locator{CSS: "#flash"}, Hidden: true}},
		}},
		{"fill a range and a date input", []scene.Action{
			{Fill: &scene.FillAction{Into: scene.Locator{Label: "Volume"}, Text: "70"}},
			expectOut("vol 70"),
			{Fill: &scene.FillAction{Into: scene.Locator{Label: "Due date"}, Text: "2026-12-31"}},
			expectOut("due 2026-12-31"),
			{Fill: &scene.FillAction{Into: scene.Locator{CSS: "label:has(#vol)"}, Text: "40"}},
			expectOut("vol 40"),
			{Fill: &scene.FillAction{Into: scene.Locator{Frame: &scene.Locator{CSS: "#settings"}, Label: "Brightness"}, Text: "35"}},
			expectOut("brightness 35"),
		}},
		{"fill values that the browser writes in another form", []scene.Action{
			{Fill: &scene.FillAction{Into: scene.Locator{Label: "Accent"}, Text: "#FF0000"}},
			expectOut("accent #ff0000"),
			{Fill: &scene.FillAction{Into: scene.Locator{Label: "Meeting"}, Text: "2026-12-31T10:00:00"}},
			expectOut("meeting 2026-12-31T10:00"),
		}},
		{"fill the value that a range already has", []scene.Action{
			{Fill: &scene.FillAction{Into: scene.Locator{Label: "Volume"}, Text: "20"}},
			expectOut("-"),
		}},
		{"fill waits for read-only fields to become editable", []scene.Action{
			{JS: "unlockLater()"},
			{Fill: &scene.FillAction{Into: scene.Locator{Label: "Start"}, Text: "2026-01-01"}},
			expectOut("start 2026-01-01"),
			{JS: "unlockLater()"},
			{JS: `document.getElementById("note").readOnly = true`},
			{Fill: &scene.FillAction{Into: scene.Locator{Label: "Note"}, Text: "final"}},
			expectOut("note final"),
		}},
		{"pick an option of a portaled listbox", []scene.Action{
			{Click: &scene.PointerAction{Locator: scene.Locator{Role: "combobox", Name: "Country"}}},
			{Click: &scene.PointerAction{Locator: scene.Locator{Role: "option", Name: "France"}}},
			expectOut("country France"),
		}},
		{"pick a delayed autocomplete suggestion", []scene.Action{
			{Type: &scene.TypeAction{Into: scene.Locator{Placeholder: "Search city"}, Text: "pa"}},
			{Click: &scene.PointerAction{Locator: scene.Locator{Role: "option", Name: "Parma"}}},
			expectOut("city Parma"),
		}},
		{"add and remove tags", []scene.Action{
			{Type: &scene.TypeAction{Into: scene.Locator{Placeholder: "Add tag"}, Text: "go"}},
			{Key: "Enter"},
			{Type: &scene.TypeAction{Into: scene.Locator{Placeholder: "Add tag"}, Text: "web"}},
			{Key: "Enter"},
			expectOut("tags go,web"),
			{Click: &scene.PointerAction{Locator: scene.Locator{Role: "button", Name: "Remove go"}}},
			expectOut("tags web"),
		}},
		{"hover a row to show its action", []scene.Action{
			{Hover: &scene.PointerAction{Locator: *beta}},
			{Click: &scene.PointerAction{Locator: scene.Locator{Within: beta, Role: "button", Name: "Delete"}}},
			expectOut("delete Beta"),
		}},
	})

	fill := func(label, text string) scene.Action {
		return scene.Action{Fill: &scene.FillAction{Into: scene.Locator{Label: label}, Text: text}}
	}
	for _, tc := range []struct {
		name   string
		action scene.Action
		want   string
		label  string
		keep   string
	}{
		{"fill a date with a malformed value", fill("Due date", "31.12.2026"), `cannot read "31.12.2026" as a date value`, "Due date", ""},
		{"fill a range above its max", fill("Volume", "150"), `does not accept "150" (min 0, max 100, step 1)`, "Volume", "20"},
		{"type into a range", scene.Action{Type: &scene.TypeAction{Into: scene.Locator{Label: "Volume"}, Text: "70"}}, "has a picker in place of text; use fill", "Volume", "20"},
		{"type into the label of a range", scene.Action{Type: &scene.TypeAction{Into: scene.Locator{CSS: "label:has(#vol)"}, Text: "70"}}, "has a picker in place of text; use fill", "Volume", "20"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if err := sess.Navigate(ctx, base+"/forms"); err != nil {
				t.Fatal(err)
			}
			err := runActions(ctx, sess, tc.action)
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("got %v, want an error with %q", err, tc.want)
			}
			// The input keeps its value, and the page gets no events.
			if err := runActions(ctx, sess, scene.Action{Expect: &scene.ExpectAction{Locator: scene.Locator{Label: tc.label}, Value: &tc.keep}}, expectOut("-")); err != nil {
				t.Fatal(err)
			}
		})
	}
}

func TestKitchenSinkFlaky(t *testing.T) {
	ctx, sess, base := openKitchenSink(t)
	ack := func(server string) scene.Action {
		return scene.Action{Click: &scene.PointerAction{Locator: scene.Locator{Within: &scene.Locator{CSS: "tr", HasText: server}, Role: "button", Name: "Ack"}}}
	}
	runKitchenCases(ctx, t, sess, base+"/flaky", []kitchenCase{
		{"click in a table that rebuilds its rows on a press", []scene.Action{
			ack("Server B"), expectOut("ack Server B"),
			ack("Server A"), expectOut("ack Server A"),
		}},
		{"click a button under a sticky header", []scene.Action{
			{JS: `scrollTo(0, document.getElementById("archive").offsetTop - 40)`},
			{Expect: &scene.ExpectAction{Locator: scene.Locator{CSS: "#archive"}}},
			{JS: `const r = document.getElementById("archive").getBoundingClientRect();
				if (document.elementFromPoint(r.x + r.width / 2, r.y + r.height / 2).localName !== "header") throw new Error("the header does not cover Archive")`},
			click("Archive"), expectOut("archived"),
		}},
		{"click a button in a sticky header under a tip", []scene.Action{
			{JS: "scrollTo(0, 2000); showTip()"},
			click("Menu"), expectOut("menu y2000"),
			{DblClick: &scene.PointerAction{Locator: scene.Locator{Role: "button", Name: "Menu"}}},
			expectOut("menu twice y2000"),
		}},
		{"scroll a virtualized list to a row", []scene.Action{
			{Scroll: &scene.ScrollAction{Target: &scene.Locator{CSS: "#list"}, Y: 750 * 30}},
			click("Row 750"), expectOut("row 750"),
		}},
	})

	t.Run("a modal that opens later names itself in the error", func(t *testing.T) {
		if err := sess.Navigate(ctx, base+"/flaky"); err != nil {
			t.Fatal(err)
		}
		err := runActions(ctx, sess,
			scene.Action{JS: `scrollTo(0, document.getElementById("archive").offsetTop - 500); window.at = scrollY; lateModal()`},
			scene.Action{Wait: &scene.WaitAction{Locator: scene.Locator{Role: "dialog", HasText: "cookies"}}},
			click("Archive"))
		if err == nil || !strings.Contains(err.Error(), "is covered by <div#late>") {
			t.Fatalf("got %v", err)
		}
		// Scrolling does not help when the backdrop covers the whole view.
		if err := runActions(ctx, sess, scene.Action{JS: `if (scrollY !== window.at) throw new Error("scrolled from " + window.at + " to " + scrollY)`}); err != nil {
			t.Fatal(err)
		}
	})
}

func TestKitchenSinkCharts(t *testing.T) {
	ctx, sess, base := openKitchenSink(t)
	series := scene.Locator{CSS: "#series"}
	runKitchenCases(ctx, t, sess, base+"/charts", []kitchenCase{
		{"hover an SVG bar to show its tooltip", []scene.Action{
			{Hover: &scene.PointerAction{Locator: scene.Locator{CSS: `rect[data-month="Mar"]`}}},
			expectText("#tip", "Mar: 180"),
		}},
		{"brush a range of a canvas chart", []scene.Action{
			{Drag: &scene.DragAction{From: series, Position: at(100, 100), DX: 200}},
			expectOut("zoom 100-300"),
		}},
		{"click a point of a canvas chart", []scene.Action{
			// Point 3 is at x = 25 + 3*50, y = 100 + 60*sin(3).
			{Click: &scene.PointerAction{Locator: series, Position: at(175, 108)}},
			expectOut("point 3"),
		}},
	})
}

func TestKitchenSinkMap(t *testing.T) {
	ctx, sess, base := openKitchenSink(t)
	m := scene.Locator{CSS: "#map"}
	runKitchenCases(ctx, t, sess, base+"/map", []kitchenCase{
		{"pan, zoom, and click a marker", []scene.Action{
			{Drag: &scene.DragAction{From: m, Position: at(300, 200), DX: 100, DY: 50}},
			expectOut("view 100,50 x1"),
			// Zoom by 2 around (200, 130): the view moves to 200 - (200-100)*2, 130 - (130-50)*2.
			{Wheel: &scene.WheelAction{Locator: m, Position: at(200, 130), DY: -100}},
			expectOut("view 0,-30 x2"),
			// Cafe is at world (100, 80), now at (100*2 + 0, 80*2 - 30).
			{Click: &scene.PointerAction{Locator: m, Position: at(200, 130)}},
			expectOut("marker Cafe"),
		}},
	})
}

func TestKitchenSinkDragAndDrop(t *testing.T) {
	ctx, sess, base := openKitchenSink(t)
	runKitchenCases(ctx, t, sess, base+"/dnd", []kitchenCase{
		{"move a kanban card with pointer events", []scene.Action{
			{Drag: &scene.DragAction{From: scene.Locator{Text: "Write tests"}, To: &scene.Locator{CSS: `[aria-label="Done"]`}}},
			expectOut("Write tests in Done"),
		}},
		{"drag a split pane divider", []scene.Action{
			{Drag: &scene.DragAction{From: scene.Locator{Role: "separator", Name: "Resize"}, DX: 200}},
			expectOut("left 500"),
		}},
	})
}

func TestKitchenSinkBrowser(t *testing.T) {
	ctx, sess, base := openKitchenSink(t)
	runKitchenCases(ctx, t, sess, base+"/browser/inbox", []kitchenCase{
		{"follow pushState links and go back", []scene.Action{
			{Click: &scene.PointerAction{Locator: scene.Locator{Role: "link", Name: "Settings"}}},
			{Expect: &scene.ExpectAction{URL: "/browser/settings"}},
			expectText("#view", "View settings"),
			{Back: new(true)},
			expectText("#view", "View inbox"),
		}},
		{"click a button that its outer frame scrolls out of view", []scene.Action{
			{JS: `document.getElementById("outer").contentWindow.scrollTo(0, 0)`},
			{Click: &scene.PointerAction{Locator: scene.Locator{
				Frame: &scene.Locator{Frame: &scene.Locator{CSS: "#outer"}, CSS: "#inner"},
				Role:  "button", Name: "Pay",
			}}},
			expectOut("paid"),
		}},
		{"dismiss a confirm dialog", []scene.Action{
			{Dialog: &scene.DialogAction{}},
			click("Delete project"),
			expectOut("kept"),
		}},
	})

	t.Run("record camera and callout on a button in a scrolled frame", func(t *testing.T) {
		inner := scene.Locator{Frame: &scene.Locator{CSS: "#outer"}, CSS: "#inner"}
		pay := scene.Locator{Frame: &inner, Role: "button", Name: "Pay"}
		sc := &scene.Scene{URL: base + "/browser/inbox", Beats: []scene.Beat{
			{
				Do: []scene.Action{
					{Dialog: &scene.DialogAction{Accept: true}},
					click("Delete project"),
					expectOut("deleted"),
				},
				Camera:  &scene.Camera{Zoom: &scene.Zoom{Locator: pay}},
				Callout: &scene.Callout{Text: "Pay here", Target: &pay},
			},
			{Duration: dur(300 * time.Millisecond)},
		}}
		caps, err := sess.RecordScene(ctx, sc, []time.Duration{time.Second, 300 * time.Millisecond}, filepath.Join(t.TempDir(), "frames"))
		if err != nil {
			t.Fatal(err)
		}
		for i, c := range caps {
			if len(c.Frames) == 0 {
				t.Fatalf("beat %d has no frames", i)
			}
			for _, f := range c.Frames {
				assertImageSize(t, f.Path, 1920, 1080)
			}
		}
		el, err := sess.Resolve(ctx, pay)
		if err != nil {
			t.Fatal(err)
		}
		defer sess.Release(el)
		// The outer frame is at (400, 150) behind a 4 px border and scrolled down by 300 px;
		// the inner frame is 400 px into it, and the button 100 px into the inner frame.
		want := Rect{X: 400 + 4 + 30, Y: 150 + 4 + 400 - 300 + 100, W: el.Rect.W, H: el.Rect.H}
		for name, got := range map[string]*Rect{"zoom": caps[0].ZoomRect, "callout": caps[0].CalloutRect} {
			if got == nil || *got != want {
				t.Errorf("%s rect = %+v, want %+v", name, got, want)
			}
		}
		// The button is visible: a click reaches it through both frames.
		if err := runActions(ctx, sess, scene.Action{Click: &scene.PointerAction{Locator: pay}}, expectOut("paid")); err != nil {
			t.Fatal(err)
		}
	})

	t.Run("an unexpected confirm fails at once with a report", func(t *testing.T) {
		sc := &scene.Scene{URL: base + "/browser/inbox", Beats: []scene.Beat{{Do: []scene.Action{click("Delete project")}}}}
		start := time.Now()
		cause := sess.PreviewScene(ctx, sc, nil)
		if cause == nil || !strings.Contains(cause.Error(), `unexpected confirm dialog: "Delete the project?"`) {
			t.Fatalf("got %v", cause)
		}
		if d := time.Since(start); d > 3*time.Second {
			t.Errorf("the failure took %s", d)
		}
		dir := filepath.Join(t.TempDir(), "fail")
		reportPath, err := sess.WriteFailReport(dir, cause)
		if err != nil {
			t.Fatal(err)
		}
		assert1080pPNG(t, filepath.Join(dir, "screenshot.png"))
		report, err := os.ReadFile(reportPath)
		if err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(string(report), "unexpected confirm dialog") {
			t.Errorf("report.md misses the cause:\n%s", report)
		}
	})
}

func TestKitchenSinkAuth(t *testing.T) {
	ctx, sess, base := openKitchenSink(t)
	runKitchenCases(ctx, t, sess, base+"/auth", []kitchenCase{
		{"log in, then keep the token after a reload", []scene.Action{
			{Fill: &scene.FillAction{Into: scene.Locator{Label: "Username"}, Text: "ann"}},
			{Fill: &scene.FillAction{Into: scene.Locator{Label: "Password"}, Text: "secret"}},
			click("Log in"),
			{Wait: &scene.WaitAction{Response: "/api/data", Status: 200}},
			{Expect: &scene.ExpectAction{URL: "/auth/dashboard"}},
			expectOut("data ok"),
			{Expect: &scene.ExpectAction{Locator: scene.Locator{Text: "invoice 2"}}},
			{Reload: new(true)},
			{Wait: &scene.WaitAction{Response: "/api/data", Status: 200}},
			expectOut("data ok"),
		}},
		{"a bad token gets 401", []scene.Action{
			{JS: `localStorage.setItem("token", "bad"); history.pushState({}, "", "/auth/dashboard")`},
			{Reload: new(true)},
			{Wait: &scene.WaitAction{Response: "/api/data", Status: 401}},
			expectOut("data 401"),
		}},
	})
}
