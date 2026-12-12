package browser

import (
	"context"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/r13v/reel/internal/scene"
)

// envPages repeat what the clock, wait, auth, and tab actions meet in real apps: a chart that
// adds a point every 10 seconds, an API that answers late, a page behind a token and a session
// cookie, and a link that opens a report in a new tab.
var envPages = map[string]string{
	"/chart": `<!doctype html><html><body><div id="n">0</div><div id="t"></div>
		<script>
			let n = 0;
			const show = () => { document.getElementById("t").textContent = new Date().toISOString().slice(0, 16); };
			show();
			setInterval(() => { n++; document.getElementById("n").textContent = n; show(); }, 10000);
			setTimeout(() => { window.ready = true; }, 300);
		</script>
	</body></html>`,
	"/api-page": `<!doctype html><html><body><div id="out">-</div>
		<button onclick="fetch('/api/data').then((r) => r.text()).then((v) => { out.textContent = v; })">Load</button>
		<button onclick="fetch('/api/fast')">Fast</button>
	</body></html>`,
	"/opener": `<!doctype html><html><body><div id="out">-</div>
		<a href="/popup" target="_blank">Report</a>
		<a href="/closer" target="_blank">Sign in</a>
		<button onclick="out.textContent = 'opener'">Here</button>
	</body></html>`,
	"/closer": `<!doctype html><html><body><button onclick="window.close()">Done</button><button onmousedown="window.close()">Quit</button></body></html>`,
	"/ticker": `<!doctype html><html><body><div id="n">0</div>
		<script>let n = 0; setInterval(() => { n++; document.getElementById("n").textContent = n; }, 50);</script>
	</body></html>`,
	"/popup": `<!doctype html><html><body><div id="out">-</div><div id="t"></div>
		<button onclick="out.textContent = 'pong'">Ping</button>
		<script>document.getElementById("t").textContent = new Date().toISOString().slice(0, 10);</script>
	</body></html>`,
}

type envServer struct {
	url        string
	otherURL   string
	otherToken atomic.Value // the X-Token that the other origin got
}

// startEnvServer serves envPages. /secure needs the X-Token header t0k and the sid
// cookie abc; /secure loads an image from another origin, and /popup shows whether it got them.
func startEnvServer(t *testing.T) *envServer {
	t.Helper()
	es := &envServer{}
	es.otherToken.Store("")
	other := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		es.otherToken.Store(r.Header.Get("X-Token"))
	}))
	t.Cleanup(other.Close)
	es.otherURL = other.URL

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		authed := r.Header.Get("X-Token") == "t0k"
		if c, err := r.Cookie("sid"); err != nil || c.Value != "abc" {
			authed = false
		}
		switch r.URL.Path {
		case "/api/data":
			time.Sleep(400 * time.Millisecond)
			_, _ = w.Write([]byte("data"))
			return
		case "/api/fast":
			return
		case "/secure":
			if !authed {
				http.Error(w, "unauthorized", http.StatusUnauthorized)
				return
			}
			w.Header().Set("Content-Type", "text/html")
			_, _ = w.Write([]byte(`<!doctype html><body><div id="out">welcome</div><div id="ls"></div>
				<a href="/popup" target="_blank">Report</a><img src="` + other.URL + `/pixel">
				<script>document.getElementById("ls").textContent = localStorage.getItem("theme");</script></body>`))
			return
		case "/popup":
			w.Header().Set("Content-Type", "text/html")
			_, _ = w.Write([]byte(envPages["/popup"] + `<div id="auth">` + map[bool]string{true: "authed", false: "anonymous"}[authed] + `</div>`))
			return
		}
		body, ok := envPages[r.URL.Path]
		if !ok {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "text/html")
		_, _ = w.Write([]byte(body))
	}))
	t.Cleanup(srv.Close)
	es.url = srv.URL
	return es
}

func openEnvSession(t *testing.T, auth *Auth) (context.Context, *Session) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	t.Cleanup(cancel)
	sess, err := Open(ctx, Options{Headless: true, ProfileDir: filepath.Join(t.TempDir(), "profile"), Auth: auth})
	if err != nil {
		t.Fatalf("Open headless session failed: %v", err)
	}
	t.Cleanup(func() { _ = sess.Close() })
	return ctx, sess
}

func expectText(css, want string) scene.Action {
	return scene.Action{Expect: &scene.ExpectAction{Locator: scene.Locator{CSS: css}, Value: &want}}
}

func dur(d time.Duration) *scene.Duration { return &scene.Duration{Duration: d} }

func TestClockAndWaits(t *testing.T) {
	es := startEnvServer(t)
	ctx, sess := openEnvSession(t, nil)

	sc := &scene.Scene{URL: es.url + "/chart", Clock: &scene.Clock{Start: "2026-06-01T10:00:00Z"}, Beats: []scene.Beat{{Do: []scene.Action{
		expectText("#t", "2026-06-01T10:00"),
		{Wait: &scene.WaitAction{JS: "window.ready"}},
		{JS: "window.t0 = performance.now()"},
	}}}}
	if err := sess.PreviewScene(ctx, sc, nil); err != nil {
		t.Fatal(err)
	}
	start := time.Now()
	if err := runActions(ctx, sess, scene.Action{Clock: &scene.ClockAction{Advance: dur(60 * time.Second)}}); err != nil {
		t.Fatal(err)
	}
	if took := time.Since(start); took > time.Second {
		t.Errorf("a 60s advance took %s, want under 1s", took)
	}
	if err := runActions(ctx, sess,
		expectText("#n", "6"),
		expectText("#t", "2026-06-01T10:01"),
		scene.Action{Wait: &scene.WaitAction{JS: "performance.now() - window.t0 >= 60000"}},
		// The clock keeps its time across a reload.
		scene.Action{Reload: new(true)},
		expectText("#t", "2026-06-01T10:01"),
		expectText("#n", "0"),
	); err != nil {
		t.Fatal(err)
	}

	for _, tc := range []struct {
		name string
		wait scene.WaitAction
		want string
	}{
		{"falsy js", scene.WaitAction{JS: "window.nope", Timeout: dur(300 * time.Millisecond)}, `js "window.nope" is falsy`},
		{"throwing js", scene.WaitAction{JS: "missing.x", Timeout: dur(300 * time.Millisecond)}, "missing is not defined"},
		{"pending promise", scene.WaitAction{JS: "new Promise(() => {})", Timeout: dur(300 * time.Millisecond)}, "timed out"},
	} {
		start := time.Now()
		if err := runActions(ctx, sess, scene.Action{Wait: &tc.wait}); err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%s: got %v, want %q", tc.name, err, tc.want)
		}
		if took := time.Since(start); took > 2*time.Second {
			t.Errorf("%s: a wait with a 300ms timeout took %s", tc.name, took)
		}
	}

	if err := sess.Navigate(ctx, es.url+"/api-page"); err != nil {
		t.Fatal(err)
	}
	if err := runActions(ctx, sess,
		click("Load"),
		scene.Action{Wait: &scene.WaitAction{Response: "/api/data", Status: 200}},
		expectOut("data"),
		// The response of Fast arrives before the wait starts: it still counts.
		click("Fast"),
		scene.Action{Pause: dur(300 * time.Millisecond)},
	); err != nil {
		t.Fatal(err)
	}
	if err := runActions(ctx, sess, click("Fast"), scene.Action{Wait: &scene.WaitAction{Response: "/api/fast"}}); err != nil {
		t.Fatalf("fast response: %v", err)
	}
	// A response from before the previous action does not count.
	if err := runActions(ctx, sess, click("Fast"), scene.Action{Pause: dur(300 * time.Millisecond)}, scene.Action{Wait: &scene.WaitAction{Response: "/api/fast", Timeout: dur(300 * time.Millisecond)}}); err == nil {
		t.Fatal("a response from before the previous action counted")
	}
	if err := runActions(ctx, sess, click("Fast"), scene.Action{Wait: &scene.WaitAction{Response: "/api/fast", Status: 404, Timeout: dur(500 * time.Millisecond)}}); err == nil || !strings.Contains(err.Error(), `no 404 response for "/api/fast"`) {
		t.Fatalf("wrong status: got %v", err)
	}
}

func TestAuthAndTabs(t *testing.T) {
	es := startEnvServer(t)
	host := strings.TrimPrefix(es.url, "http://")
	auth := &Auth{
		Headers: map[string]string{"X-Token": "t0k"},
		Storage: &StorageState{
			Cookies: []storageCookie{{Name: "sid", Value: "abc", Domain: strings.Split(host, ":")[0], Path: "/", Expires: -1}},
			Origins: []storageOrigin{{Origin: es.url, LocalStorage: []struct {
				Name  string `json:"name"`
				Value string `json:"value"`
			}{{Name: "theme", Value: "dark"}}}},
		},
	}
	ctx, sess := openEnvSession(t, auth)

	sc := &scene.Scene{URL: es.url + "/secure", Clock: &scene.Clock{Start: "2026-06-01T10:00:00Z"}, Beats: []scene.Beat{{Do: []scene.Action{
		expectOut("welcome"),
		expectText("#ls", "dark"),
		{Click: &scene.PointerAction{Locator: scene.Locator{Role: "link", Name: "Report"}}},
		{Tab: &scene.TabAction{URL: "/popup"}},
		// The new tab got the headers on its first request, and the clock after a reload.
		expectText("#auth", "authed"),
		expectText("#t", "2026-06-01"),
		click("Ping"),
		expectOut("pong"),
		{Tab: &scene.TabAction{Index: 1}},
		expectOut("welcome"),
		// A second switch keeps the state of the tab.
		{Tab: &scene.TabAction{Index: 2}},
		expectOut("pong"),
	}}}}
	if err := sess.PreviewScene(ctx, sc, nil); err != nil {
		t.Fatal(err)
	}
	if got := es.otherToken.Load(); got != "" {
		t.Errorf("another origin got the X-Token header %q", got)
	}

	if err := runActions(ctx, sess, scene.Action{Tab: &scene.TabAction{Index: 5}}); err == nil || !strings.Contains(err.Error(), "no tab 5") {
		t.Errorf("missing tab: got %v", err)
	}
}

func TestTabEdgeCases(t *testing.T) {
	es := startEnvServer(t)
	ctx, sess := openEnvSession(t, nil)

	// A popup closes itself, and the recording goes back to the first tab.
	sc := &scene.Scene{URL: es.url + "/opener", Beats: []scene.Beat{
		{Do: []scene.Action{
			{Click: &scene.PointerAction{Locator: scene.Locator{Role: "link", Name: "Sign in"}}},
			{Tab: &scene.TabAction{URL: "/closer"}},
		}},
		{Do: []scene.Action{click("Done"), {Tab: &scene.TabAction{Index: 1}}, click("Here"), expectOut("opener")}},
	}}
	caps, err := sess.RecordScene(ctx, sc, []time.Duration{time.Second, time.Second}, t.TempDir())
	if err != nil {
		t.Fatalf("popup that closes itself: %v", err)
	}
	late := 0
	for _, f := range caps[1].Frames {
		if f.Timestamp > 0.3 {
			late++
		}
	}
	if late < 3 {
		t.Fatalf("the beat with tab switches has %d frames after 0.3s, want at least 3", late)
	}

	// A popup closes itself on the press, before reel releases the button.
	quit := &scene.Scene{URL: es.url + "/opener", Beats: []scene.Beat{{Do: []scene.Action{
		{Click: &scene.PointerAction{Locator: scene.Locator{Role: "link", Name: "Sign in"}}},
		{Tab: &scene.TabAction{URL: "/closer"}},
		click("Quit"),
		{Tab: &scene.TabAction{Index: 1}},
		click("Here"),
		expectOut("opener"),
	}}}}
	if _, err := sess.RecordScene(ctx, quit, []time.Duration{time.Second}, t.TempDir()); err != nil {
		t.Fatalf("popup that closes itself on a press: %v", err)
	}

	// With a clock, a tab named by index right after the click gets the clock too.
	ctx2, sess2 := openEnvSession(t, nil)
	clocked := &scene.Scene{URL: es.url + "/opener", Clock: &scene.Clock{Start: "2026-06-01T10:00:00Z"}, Beats: []scene.Beat{{Do: []scene.Action{
		{Click: &scene.PointerAction{Locator: scene.Locator{Role: "link", Name: "Report"}}},
		{Tab: &scene.TabAction{Index: 2}},
		expectText("#t", "2026-06-01"),
	}}}}
	if err := sess2.PreviewScene(ctx2, clocked, nil); err != nil {
		t.Fatalf("tab by index with a clock: %v", err)
	}
}

func TestClockLongAdvance(t *testing.T) {
	es := startEnvServer(t)
	ctx, sess := openEnvSession(t, nil)
	sc := &scene.Scene{URL: es.url + "/ticker", Clock: &scene.Clock{Start: "2026-06-01T10:00:00Z"}, Beats: []scene.Beat{{Do: []scene.Action{
		// 144000 runs of a 50ms interval.
		{Clock: &scene.ClockAction{Advance: dur(2 * time.Hour)}},
		{Wait: &scene.WaitAction{JS: "Number(document.getElementById('n').textContent) >= 144000"}},
	}}}}
	if err := sess.PreviewScene(ctx, sc, nil); err != nil {
		t.Fatalf("long advance: %v", err)
	}
}
