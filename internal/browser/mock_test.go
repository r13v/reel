package browser

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"gopkg.in/yaml.v3"

	"github.com/r13v/reel/internal/scene"
)

func parseMock(t *testing.T, raw string) scene.Mock {
	t.Helper()
	var m scene.Mock
	if err := yaml.Unmarshal([]byte(raw), &m); err != nil {
		t.Fatal(err)
	}
	if err := m.Validate(); err != nil {
		t.Fatal(err)
	}
	return m
}

func previewMocks(ctx context.Context, sess *Session, url string, mocks []scene.Mock, actions ...scene.Action) error {
	return sess.PreviewScene(ctx, &scene.Scene{URL: url, Mock: mocks, Beats: []scene.Beat{{Do: actions}}}, nil)
}

func TestKitchenSinkMock(t *testing.T) {
	ctx, sess, base := openKitchenSink(t)
	svg := filepath.Join(t.TempDir(), "logo.svg")
	if err := os.WriteFile(svg, []byte(`<svg xmlns="http://www.w3.org/2000/svg" width="7" height="7"/>`), 0o600); err != nil {
		t.Fatal(err)
	}
	js := func(expr string) scene.Action { return scene.Action{JS: expr} }
	mock := func(raw string) scene.Action {
		m := parseMock(t, raw)
		return scene.Action{Mock: &m}
	}
	rules := []scene.Mock{
		parseMock(t, `{url: /mock, body: the page itself}`),
		parseMock(t, `{url: /api/tasks, json: [{id: 1, due: 2026-06-01}]}`),
		parseMock(t, `{url: /api/tasks, method: post, status: 201, headers: {X-Demo: "yes"}}`),
		parseMock(t, `{url: /logo, file: `+svg+`}`),
		parseMock(t, `{url: /graphql, bodyContains: GetTasks, body: tasks}`),
		parseMock(t, `{url: /graphql, bodyContains: GetUser, body: user}`),
		parseMock(t, `{url: /never, body: x}`),
	}
	_, port, _ := strings.Cut(strings.TrimPrefix(base, "http://"), ":")
	start := time.Now()
	err := previewMocks(ctx, sess, base+"/mock", rules,
		expectOut("-"),
		js(`send("/api/tasks")`), expectOut(`200 [{"due":"2026-06-01","id":1}]`),
		js(`post("/api/tasks", {})`), expectOut("201 yes"),
		js(`logo.src = "/logo"`), scene.Action{Wait: &scene.WaitAction{JS: "logo.naturalWidth === 7"}},
		js(`post("/graphql", {query: "GetTasks"})`), expectOut("200 tasks"),
		js(`post("/graphql", {query: "GetUser"})`), expectOut("200 user"),

		js(`send(other + "/api/tasks")`), expectOut(`200 [{"due":"2026-06-01","id":1}]`),
		js(`post(other + "/api/tasks", {})`), expectOut("201 yes"),
		js(`post(other + "/graphql", {query: "GetUser"})`), expectOut("200 user"),
		mock(`{url: "HTTP://LOCALHOST:`+port+`/slow", body: done, delay: 1s}`),
		js(`window.t0 = performance.now(); void post(other + "/slow", {})`), scene.Action{Wait: &scene.WaitAction{Response: "/slow"}},
		scene.Action{Wait: &scene.WaitAction{JS: "performance.now() - t0 > 900", Timeout: dur(100 * time.Millisecond)}},
		scene.Action{Wait: &scene.WaitAction{JS: `out.textContent === "200 done"`}},
		js(`fetch(other + "/slow", {signal: AbortSignal.timeout(100)}).catch(() => {})`),

		mock(`{url: /api/tasks, method: POST, status: 500, json: {error: boom}, delay: 1s}`),
		js(`post("/api/tasks", {})`), scene.Action{Wait: &scene.WaitAction{Response: "/api/tasks", Status: 500}},
		expectOut(`500 {"error":"boom"}`),
		mock(`{url: /api/tasks, method: POST, passthrough: true}`),
		js(`post("/api/tasks", {})`), expectOut("405 Method Not Allowed"),
		js(`post(other + "/api/tasks", {})`), expectOut("network error"),
		mock(`{url: /api/tasks, abort: true}`),
		js(`send("/api/tasks")`), expectOut("network error"),
	)
	if err != nil {
		t.Fatal(err)
	}
	if _, _, responses := sess.watch.logs(); strings.Contains(strings.Join(responses, "\n"), "paused request") {
		t.Errorf("a request that the page cancelled is in the log: %q", responses)
	}
	if took := time.Since(start); took < time.Second {
		t.Errorf("the scene took %s: delay had no effect", took)
	}
	if got := strings.Join(sess.UnusedMocks(), "|"); got != "/mock|/never" {
		t.Errorf("unused scene rules = %q, want the page and /never", got)
	}
}

func TestUnusedMockActionFailsScene(t *testing.T) {
	ctx, sess, base := openKitchenSink(t)
	typo := parseMock(t, `{url: /api/taks, method: post, bodyContains: Save, status: 500}`)
	sc := &scene.Scene{URL: base + "/mock", Beats: []scene.Beat{{Do: []scene.Action{{Mock: &typo}}}}}
	_, err := sess.RecordScene(ctx, sc, []time.Duration{time.Second}, t.TempDir())
	if err == nil || !strings.Contains(err.Error(), `no request matched POST /api/taks (bodyContains "Save")`) {
		t.Fatalf("got %v", err)
	}
	path, reportErr := sess.WriteFailReport(t.TempDir(), err)
	if reportErr != nil {
		t.Fatal(reportErr)
	}
	report, readErr := os.ReadFile(path)
	if readErr != nil {
		t.Fatal(readErr)
	}
	if !strings.Contains(string(report), "Mock rules that matched no request (1)") {
		t.Errorf("report.md misses the unused rule:\n%s", report)
	}
}

func TestMockStream(t *testing.T) {
	ctx, sess, base := openKitchenSink(t)
	sse := filepath.Join(t.TempDir(), "chat.sse")
	if err := os.WriteFile(sse, []byte("data: a\n\ndata: b\n\n: delay 400ms\ndata: c\n\ndata: [DONE]\n\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	rules := []scene.Mock{
		parseMock(t, `{url: /chat, method: POST, file: `+sse+`, every: 100ms}`),
		parseMock(t, `{url: /endless, body: "data: a\n\n: delay 1h\ndata: b", every: 50ms}`),
	}
	late := parseMock(t, `{url: /chat, status: 429, headers: {Content-Type: text/plain}, body: "slow\n\ndown", every: 100ms}`)
	const want = "200 | text/event-stream | true | data: a | data: b | pause data: c | data: [DONE]"
	err := previewMocks(ctx, sess, base+"/mock", rules,
		scene.Action{JS: `stream("/chat", {method: "POST", body: "{}"})`}, expectOut(want),
		scene.Action{JS: `stream(other + "/chat", {method: "POST", headers: {"Content-Type": "application/json"}, body: "{}"})`}, expectOut(want),
		scene.Action{Mock: &late},
		scene.Action{JS: `stream("/chat")`}, expectOut("429 | text/plain | true | slow | down"),
		scene.Action{JS: `void stream("/endless")`}, scene.Action{Wait: &scene.WaitAction{Response: "/endless"}},
	)
	if err != nil {
		t.Fatal(err)
	}
}

func TestMockStreamPermission(t *testing.T) {
	var state StorageState
	if err := json.Unmarshal([]byte(`{"origins": [{"origin": "https://reel.test", "localStorage": [{"name": "a", "value": "b"}]}]}`), &state); err != nil {
		t.Fatal(err)
	}
	for sceneURL, want := range map[string]string{"https://reel.test/": "granted", "http://reel.test/": "prompt"} {
		ctx, sess := openEnvSession(t, &Auth{Storage: &state})
		sess.SetBaseURL(sceneURL)
		rule := parseMock(t, `{url: /chat, body: "data: a", every: 50ms}`)
		if err := sess.setupNetwork(ctx, &scene.Scene{URL: sceneURL, Mock: []scene.Mock{rule}}); err != nil {
			t.Fatal(err)
		}
		for _, act := range []scene.Action{
			{JS: `navigator.permissions.query({name: "loopback-network"}).then((p) => { document.body.innerHTML = "<p id=out>" + p.state; })`},
			expectOut(want),
		} {
			if err := sess.RunAction(ctx, act, ActionHooks{}); err != nil {
				t.Errorf("%s: %v", sceneURL, err)
			}
		}
	}
}
