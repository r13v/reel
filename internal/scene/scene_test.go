package scene

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func writeTempFile(t *testing.T, dir, rel, content string) string {
	t.Helper()
	p := filepath.Join(dir, rel)
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
	return p
}

func TestLoadSpecExampleWithInclude(t *testing.T) {
	dir := t.TempDir()
	writeTempFile(t, dir, "flows/login.yaml", `
hide:
  - ".dev-toolbar"
setup:
  - goto: /login
  - type: {into: {label: Email}, text: "demo@example.com"}
  - key: Enter
`)
	scenePath := writeTempFile(t, dir, "scene.yaml", `
url: http://localhost:3000/tasks
voice: {provider: gemini, voice: Kore, style: "calm, friendly"}
include: [flows/login.yaml]
hide:
  - "#debug"
setup:
  - goto: /tasks
beats:
  - say: Here is the task list before the change.
    chapter: Before
  - say: Filter to open tasks with one click.
    do:
      - click: {role: button, name: Open only}
      - wait: {text: 3 tasks}
    camera: {zoom: {css: "#count"}}
  - say: Then save the view.
    chapter: Save view
    do:
      - click: {role: button, name: Save view}
      - type: {into: {label: View name}, text: Open work}
      - key: Enter
      - expect: {text: Open work}
`)

	s, err := Load(scenePath)
	if err != nil {
		t.Fatalf("Load failed: %v", err)
	}
	if s.URL != "http://localhost:3000/tasks" {
		t.Fatalf("unexpected url: %q", s.URL)
	}
	if len(s.Hide) != 2 || s.Hide[0] != ".dev-toolbar" || s.Hide[1] != "#debug" {
		t.Fatalf("unexpected hide merge: %#v", s.Hide)
	}
	if len(s.Setup) != 4 || s.Setup[0].Goto != "/login" || s.Setup[3].Goto != "/tasks" {
		t.Fatalf("unexpected setup merge: %#v", s.Setup)
	}
	if len(s.Beats) != 3 {
		t.Fatalf("expected 3 beats, got %d", len(s.Beats))
	}
	if s.Beats[1].Camera == nil || s.Beats[1].Camera.Zoom == nil || s.Beats[1].Camera.Zoom.CSS != "#count" {
		t.Fatalf("expected camera zoom on #count, got %#v", s.Beats[1].Camera)
	}
	if s.Beats[1].Do[1].Wait == nil || s.Beats[1].Do[1].Wait.Text != "3 tasks" {
		t.Fatalf("expected wait text 3 tasks, got %#v", s.Beats[1].Do[1].Wait)
	}
	if s.Beats[2].Do[3].Expect == nil || s.Beats[2].Do[3].Expect.Text != "Open work" {
		t.Fatalf("expected expect text Open work, got %#v", s.Beats[2].Do[3].Expect)
	}
}

func TestLoadAllActionTypesAndSlides(t *testing.T) {
	dir := t.TempDir()
	scenePath := writeTempFile(t, dir, "full.yaml", `
url: https://example.com/app
voice: {provider: openai, voice: alloy, model: gpt-4o-mini-tts, baseUrl: http://127.0.0.1:8880/v1}
beats:
  - card: {kind: title, title: "Saved Views", subtitle: "Demo"}
    duration: 2.5s
    chapter: Intro
  - diff: {path: "app.go", base: "HEAD~1", head: "HEAD", title: "Core change"}
    say: "Look at the diff."
  - say: "Exercise every action."
    do:
      - goto: /items
      - back: true
      - reload: true
      - click: {within: {css: dialog}, role: button, name: Save, nth: 1}
      - dblclick: {testid: row-1}
      - hover: {text: Details}
      - move: {x: 100, y: 200}
      - click: {css: canvas, position: {rx: 0.5, ry: 0.25}, button: right, modifiers: [Shift, Cmd]}
      - type: {into: {label: Title}, text: "Hello", clear: true, delay: 50ms}
      - key: Cmd+K
      - select: {in: {label: Status}, value: open}
      - drag: {from: {testid: a}, to: {testid: b}}
      - scroll: {y: 400}
      - upload: {into: {css: "input[type=file]"}, files: ["fixture.txt"]}
      - wait: {url: "/items", timeout: 5s}
      - pause: 300ms
      - expect: {css: "#title", value: "Hello"}
      - skip:
          - pause: 1s
          - wait: {css: ".spinner", hidden: true}
      - js: "window.scrollTo(0, 0)"
      - dialog: {accept: true, text: "confirm-name"}
      - fill: {into: {label: Query}, text: "{\"a\": 1}"}
      - check: {role: switch, name: Wi-Fi}
      - uncheck: {label: Remember me}
      - wheel: {css: "#map", position: {x: 10, y: 20}, dy: -360}
      - wheel: {dx: 120}
      - drag: {from: {css: ".handle"}, position: {rx: 0, ry: 0.5}, dx: 240, dy: -80}
    camera:
      zoom: {css: "#panel", scale: 1.8}
      highlight: {testid: row-1}
      dim: {css: "#panel"}
    callout:
      text: "Updated row"
      target: {testid: row-1}
      position: top-right
  - card: {kind: end, title: "Done"}
    duration: 2s
`)

	s, err := Load(scenePath)
	if err != nil {
		t.Fatalf("Load failed: %v", err)
	}
	if s.Beats[0].Duration.Duration != 2500*time.Millisecond {
		t.Fatalf("expected 2.5s duration, got %v", s.Beats[0].Duration.Duration)
	}
	if d := s.Beats[2].Do[19].Dialog; d == nil || !d.Accept || *d.Text != "confirm-name" {
		t.Fatalf("expected dialog accept with text, got %+v", d)
	}
	uploadPath := s.Beats[2].Do[13].Upload.Files[0]
	if !filepath.IsAbs(uploadPath) || filepath.Base(uploadPath) != "fixture.txt" {
		t.Fatalf("expected resolved upload path, got %q", uploadPath)
	}
	checkPointerOptions(t, s.Beats[2].Do)
}

// checkPointerOptions checks the inline locator and options of click, wheel, and drag.
func checkPointerOptions(t *testing.T, do []Action) {
	t.Helper()
	if c := do[7].Click; c == nil || c.CSS != "canvas" || *c.Position.RY != 0.25 || c.Button != "right" || len(c.Modifiers) != 2 {
		t.Fatalf("expected click with options, got %+v", c)
	}
	if w := do[23].Wheel; w == nil || w.CSS != "#map" || *w.Position.Y != 20 || w.DY != -360 {
		t.Fatalf("expected wheel over #map, got %+v", w)
	}
	if d := do[25].Drag; d == nil || d.To != nil || d.DX != 240 || d.DY != -80 || *d.Position.RX != 0 {
		t.Fatalf("expected relative drag, got %+v", d)
	}
}

func TestRelativeFileURLResolution(t *testing.T) {
	dir := t.TempDir()
	scenePath := writeTempFile(t, dir, "scene.yaml", `
url: file:app.html
voice: {provider: espeak}
beats:
  - say: Hello
`)
	s, err := Load(scenePath)
	if err != nil {
		t.Fatalf("Load failed: %v", err)
	}
	if !strings.HasPrefix(s.URL, "file:///") || !strings.HasSuffix(s.URL, "/app.html") {
		t.Fatalf("expected resolved file:/// URL, got %q", s.URL)
	}
}

func TestIncludeCycleRejected(t *testing.T) {
	dir := t.TempDir()
	writeTempFile(t, dir, "a.yaml", "include: [b.yaml]\n")
	writeTempFile(t, dir, "b.yaml", "include: [a.yaml]\n")
	scenePath := writeTempFile(t, dir, "main.yaml", `
url: http://localhost:3000
voice: {provider: say}
include: [a.yaml]
beats:
  - say: hi
`)
	_, err := Load(scenePath)
	if err == nil || !strings.Contains(err.Error(), "cycle") {
		t.Fatalf("expected include cycle error, got: %v", err)
	}
}

func TestIncludeClockAndAuth(t *testing.T) {
	dir := t.TempDir()
	writeTempFile(t, filepath.Join(dir, "auth"), "auth.yaml", "auth: {headers: {X-Token: \"${TOKEN}\"}, storageState: state.json}\n")
	scenePath := writeTempFile(t, dir, "main.yaml", `
url: http://localhost:3000
include: [auth/auth.yaml]
clock: {start: "2026-06-01T10:00:00Z"}
beats:
  - do:
      - clock: {advance: 60s}
      - wait: {response: /api/data, status: 200}
      - wait: {js: "window.ready"}
      - tab: {index: 2}
`)
	sc, err := Load(scenePath)
	if err != nil {
		t.Fatal(err)
	}
	if want := filepath.Join(dir, "auth", "state.json"); sc.Auth.StorageState != want {
		t.Fatalf("storageState = %q, want %q (relative to the include)", sc.Auth.StorageState, want)
	}
	if sc.Auth.Headers["X-Token"] != "${TOKEN}" || sc.Clock.Start != "2026-06-01T10:00:00Z" {
		t.Fatalf("auth/clock not loaded: %+v %+v", sc.Auth, sc.Clock)
	}

	writeTempFile(t, dir, "clock.yaml", "clock: {start: \"2026-06-01T10:00:00Z\"}\n")
	dupPath := writeTempFile(t, dir, "dup.yaml", `
url: http://localhost:3000
include: [clock.yaml]
clock: {start: "2026-06-01T10:00:00Z"}
beats:
  - duration: 1s
`)
	if _, err := Load(dupPath); err == nil || !strings.Contains(err.Error(), "clock is set in more than one file") {
		t.Fatalf("expected duplicate clock error, got: %v", err)
	}
}

func TestIncludeRejectsUnknownTopLevelFields(t *testing.T) {
	dir := t.TempDir()
	writeTempFile(t, dir, "inc.yaml", "url: http://localhost:3000\n")
	scenePath := writeTempFile(t, dir, "main.yaml", `
url: http://localhost:3000
voice: {provider: say}
include: [inc.yaml]
beats:
  - say: hi
`)
	_, err := Load(scenePath)
	if err == nil {
		t.Fatal("expected error when include specifies url")
	}
}

func TestValidationErrors(t *testing.T) {
	tests := []struct {
		name    string
		yaml    string
		wantErr string
	}{
		{
			name: "unknown field",
			yaml: `
url: http://localhost:3000
bogus: 123
beats:
  - card: {kind: title, title: Hi}
    duration: 1s
`,
			wantErr: "bogus",
		},
		{
			name: "unknown key modifier",
			yaml: `
url: http://localhost:3000
voice: {provider: say}
beats:
  - say: hello
    do:
      - key: Comand+K
`,
			wantErr: "unknown modifier",
		},
		{
			name: "invalid provider",
			yaml: `
url: http://localhost:3000
voice: {provider: polly}
beats:
  - say: hello
`,
			wantErr: "unknown provider",
		},
		{
			name: "baseUrl on say",
			yaml: `
url: http://localhost:3000
voice: {provider: say, baseUrl: http://localhost:9000}
beats:
  - say: hello
`,
			wantErr: "baseUrl",
		},
		{
			name: "missing voice when say present",
			yaml: `
url: http://localhost:3000
beats:
  - say: hello
`,
			wantErr: "provider is required",
		},
		{
			name: "multiple operations in one action",
			yaml: `
url: http://localhost:3000
voice: {provider: say}
beats:
  - say: hi
    do:
      - click: {css: "#a"}
        key: Enter
`,
			wantErr: "exactly one operation",
		},
		{
			name: "nth zero rejected",
			yaml: `
url: http://localhost:3000
voice: {provider: say}
beats:
  - say: hi
    do:
      - click: {css: "tr", nth: 0}
`,
			wantErr: "nth must be >= 1",
		},
		{
			name: "name without role",
			yaml: `
url: http://localhost:3000
voice: {provider: say}
beats:
  - say: hi
    do:
      - click: {css: "button", name: Save}
`,
			wantErr: "name requires role",
		},
		{
			name: "first and last together",
			yaml: `
url: http://localhost:3000
voice: {provider: say}
beats:
  - say: hi
    do:
      - click: {css: "button", first: true, last: true}
`,
			wantErr: "only one of nth, first, and last",
		},
		{
			name: "xpath with role",
			yaml: `
url: http://localhost:3000
voice: {provider: say}
beats:
  - say: hi
    do:
      - click: {role: button, xpath: "//button"}
`,
			wantErr: "xpath cannot be combined with role",
		},
		{
			name: "has without anchor",
			yaml: `
url: http://localhost:3000
voice: {provider: say}
beats:
  - say: hi
    do:
      - click: {css: tr, has: {hasText: x}}
`,
			wantErr: "has: locator must specify",
		},
		{
			name: "has with nth",
			yaml: `
url: http://localhost:3000
voice: {provider: say}
beats:
  - say: hi
    do:
      - click: {css: tr, has: {css: td, nth: 2}}
`,
			wantErr: "has: nth, first, and last do not apply",
		},
		{
			name: "hidden with last",
			yaml: `
url: http://localhost:3000
voice: {provider: say}
beats:
  - say: hi
    do:
      - wait: {css: .toast, last: true, hidden: true}
`,
			wantErr: "hidden counts every match",
		},
		{
			name: "clock start not RFC 3339",
			yaml: `
url: http://localhost:3000
clock: {start: "June 1"}
beats:
  - duration: 1s
`,
			wantErr: "clock.start must be an RFC 3339 time",
		},
		{
			name: "auth headers on a file url",
			yaml: `
url: file:///tmp/a.html
auth: {headers: {Authorization: x}}
beats:
  - duration: 1s
`,
			wantErr: "auth.headers needs an http or https scene url",
		},
		{
			name: "wait js with a locator",
			yaml: `
url: http://localhost:3000
beats:
  - do:
      - wait: {js: "window.ready", css: "#a"}
`,
			wantErr: "js and response each go alone",
		},
		{
			name: "wait status without response",
			yaml: `
url: http://localhost:3000
beats:
  - do:
      - wait: {css: "#a", status: 200}
`,
			wantErr: "wait.status needs wait.response",
		},
		{
			name: "tab with url and index",
			yaml: `
url: http://localhost:3000
beats:
  - do:
      - tab: {url: /a, index: 2}
`,
			wantErr: "specify either url or index",
		},
		{
			name: "clock action without a scene clock",
			yaml: `
url: http://localhost:3000
beats:
  - do:
      - skip:
          - clock: {advance: 1s}
`,
			wantErr: "clock action needs a scene clock",
		},
		{
			name: "clock advance missing",
			yaml: `
url: http://localhost:3000
clock: {start: "2026-06-01T10:00:00Z"}
beats:
  - do:
      - clock: {}
`,
			wantErr: "clock.advance must be positive",
		},
		{
			name:    "unknown device",
			yaml:    "url: http://localhost:3000\ndevice: iPhone 99\nbeats:\n  - duration: 1s\n",
			wantErr: `unknown device "iPhone 99"; use a Playwright device name, such as "iPhone 11"`,
		},
		{
			name:    "video larger than 8192 pixels",
			yaml:    "url: http://localhost:3000\nviewport: {width: 3840, height: 2160}\ndeviceScaleFactor: 3\nbeats:\n  - duration: 1s\n",
			wantErr: "viewport x deviceScaleFactor is 11520x6480",
		},
		{
			name:    "hover on a touch screen",
			yaml:    "url: http://localhost:3000\ndevice: Pixel 7\nbeats:\n  - do:\n      - skip:\n          - hover: {css: a}\n",
			wantErr: "beats[0].do[0].skip[0]: hover, move, and wheel need a mouse",
		},
		{
			name:    "click button on a touch screen",
			yaml:    "url: http://localhost:3000\nviewport: {width: 800, height: 600}\nhasTouch: true\nsetup:\n  - click: {css: a, button: right}\nbeats:\n  - duration: 1s\n",
			wantErr: "setup[0]: a tap has no button or modifiers",
		},
		{
			name: "position with both pairs",
			yaml: `
url: http://localhost:3000
voice: {provider: say}
beats:
  - say: hi
    do:
      - click: {css: canvas, position: {x: 1, y: 2, rx: 0.5, ry: 0.5}}
`,
			wantErr: "set either x and y, or rx and ry",
		},
		{
			name: "position ratio of 1",
			yaml: `
url: http://localhost:3000
voice: {provider: say}
beats:
  - say: hi
    do:
      - hover: {css: canvas, position: {rx: 1, ry: 0.5}}
`,
			wantErr: "rx and ry must be >= 0 and < 1",
		},
		{
			name: "hover with button",
			yaml: `
url: http://localhost:3000
voice: {provider: say}
beats:
  - say: hi
    do:
      - hover: {css: canvas, button: right}
`,
			wantErr: "apply to click and dblclick only",
		},
		{
			name: "unknown modifier",
			yaml: `
url: http://localhost:3000
voice: {provider: say}
beats:
  - say: hi
    do:
      - click: {css: a, modifiers: [Hyper]}
`,
			wantErr: "unknown modifier \"Hyper\"",
		},
		{
			name: "drag with to and dx",
			yaml: `
url: http://localhost:3000
voice: {provider: say}
beats:
  - say: hi
    do:
      - drag: {from: {css: a}, to: {css: b}, dx: 10}
`,
			wantErr: "either to or dx/dy",
		},
		{
			name: "wheel without delta",
			yaml: `
url: http://localhost:3000
voice: {provider: say}
beats:
  - say: hi
    do:
      - wheel: {css: canvas}
`,
			wantErr: "non-zero dx or dy",
		},
		{
			name: "unknown mouse button",
			yaml: `
url: http://localhost:3000
voice: {provider: say}
beats:
  - say: hi
    do:
      - click: {css: a, button: back}
`,
			wantErr: "button \"back\" must be one of",
		},
		{
			name: "move without y",
			yaml: `
url: http://localhost:3000
voice: {provider: say}
beats:
  - say: hi
    do:
      - move: {x: 10}
`,
			wantErr: "to point at an element, use hover",
		},
		{
			name: "empty locator",
			yaml: `
url: http://localhost:3000
voice: {provider: say}
beats:
  - say: hi
    do:
      - click: {}
`,
			wantErr: "at least one of",
		},
		{
			name: "silent card missing duration",
			yaml: `
beats:
  - card: {kind: title, title: Hello}
`,
			wantErr: "must specify duration",
		},
		{
			name: "card with do",
			yaml: `
url: http://localhost:3000
beats:
  - card: {kind: title, title: Hello}
    duration: 2s
    do:
      - pause: 1s
`,
			wantErr: "card beat cannot have",
		},
		{
			name: "invalid card kind",
			yaml: `
beats:
  - card: {kind: banner, title: Hello}
    duration: 2s
`,
			wantErr: "card.kind",
		},
		{
			name: "dialog text without accept rejected",
			yaml: `
url: http://localhost:3000
voice: {provider: say}
beats:
  - say: hi
    do:
      - dialog: {text: x}
`,
			wantErr: "dialog.text needs accept: true",
		},
		{
			name: "nested skip rejected",
			yaml: `
url: http://localhost:3000
voice: {provider: say}
beats:
  - say: hi
    do:
      - skip:
          - skip:
              - pause: 1s
`,
			wantErr: "skip is not allowed",
		},
		{
			name: "numeric duration rejected",
			yaml: `
beats:
  - card: {kind: title, title: Hello}
    duration: 2
`,
			wantErr: "duration must be a string",
		},
		{
			name: "zoom scale <= 1",
			yaml: `
url: http://localhost:3000
voice: {provider: say}
beats:
  - say: hi
    camera: {zoom: {css: "#a", scale: 1.0}}
`,
			wantErr: "zoom.scale",
		},
		{
			name: "wait url with dangling hidden",
			yaml: `
url: http://localhost:3000
voice: {provider: say}
beats:
  - say: hi
    do:
      - wait: {url: "/done", hidden: true}
`,
			wantErr: "require a locator anchor",
		},
		{
			name: "expect url with dangling nth",
			yaml: `
url: http://localhost:3000
voice: {provider: say}
beats:
  - say: hi
    do:
      - expect: {url: "/done", nth: 1}
`,
			wantErr: "require a locator anchor",
		},
		{
			name: "expect hidden and value contradictory",
			yaml: `
url: http://localhost:3000
voice: {provider: say}
beats:
  - say: hi
    do:
      - expect: {css: "#in", hidden: true, value: "x"}
`,
			wantErr: "hidden and value cannot both be set",
		},
		{
			name: "api voice provider missing voice field",
			yaml: `
url: http://localhost:3000
voice: {provider: gemini}
beats:
  - say: hi
`,
			wantErr: "voice is required",
		},
		{
			name: "unknown hud position",
			yaml: `
url: http://localhost:3000
hud: middle
beats:
  - duration: 1s
`,
			wantErr: `hud: unknown position "middle"`,
		},
		{
			name: "hud true on an action",
			yaml: `
url: http://localhost:3000
beats:
  - duration: 1s
    do:
      - key: Enter
        hud: true
`,
			wantErr: "hud must be false",
		},
		{
			name: "hud on an action without a key HUD",
			yaml: `
url: http://localhost:3000
beats:
  - duration: 1s
    do:
      - goto: /
        hud: false
`,
			wantErr: "hud applies to key, click, and dblclick, not goto",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			p := writeTempFile(t, dir, "scene.yaml", tc.yaml)
			_, err := Load(p)
			if err == nil {
				t.Fatalf("expected error containing %q, got nil", tc.wantErr)
			}
			if !strings.Contains(err.Error(), tc.wantErr) {
				t.Fatalf("expected error containing %q, got %v", tc.wantErr, err)
			}
		})
	}
}

func TestHUDOffAndStepOptOut(t *testing.T) {
	sc, err := Load(writeTempFile(t, t.TempDir(), "scene.yaml", `
url: http://localhost:3000
hud: off
beats:
  - duration: 1s
    do:
      - key: Enter
        hud: false
      - click: {css: "#a", modifiers: [Shift]}
        hud: false
`))
	if err != nil {
		t.Fatal(err)
	}
	if sc.HUD != HUDOff {
		t.Fatalf("hud = %q, want %q", sc.HUD, HUDOff)
	}
}

func TestThemeMergeValidationAndInclude(t *testing.T) {
	def := DefaultTheme()
	if def.Accent != "#3b82f6" || def.Background != "#09090b" || def.Text != "#f8fafc" {
		t.Fatalf("unexpected DefaultTheme: %+v", def)
	}
	merged := def.Merge(Theme{Accent: "#a855f7"})
	if merged.Accent != "#a855f7" || merged.Background != def.Background || merged.Text != def.Text {
		t.Fatalf("unexpected Merge result: %+v", merged)
	}

	for _, bad := range []string{"#fff", "3b82f6", "#gggggg", "#1234567", "blue"} {
		if err := ValidateHexColor(bad); err == nil {
			t.Fatalf("expected ValidateHexColor(%q) to fail", bad)
		}
	}
	if err := ValidateHexColor("#3B82f6"); err != nil {
		t.Fatalf("expected valid hex color to pass, got %v", err)
	}

	dir := t.TempDir()
	writeTempFile(t, dir, "brand.yaml", `
theme:
  accent: "#a855f7"
  background: "#0c0a14"
`)
	mainPath := writeTempFile(t, dir, "scene.yaml", `
include:
  - brand.yaml
theme:
  accent: "#06b6d4"
beats:
  - card: {kind: title, title: Demo}
    duration: 2s
`)
	sc, err := Load(mainPath)
	if err != nil {
		t.Fatalf("Load with include theme failed: %v", err)
	}
	if sc.Theme.Accent != "#06b6d4" || sc.Theme.Background != "#0c0a14" || sc.Theme.Text != "" {
		t.Fatalf("expected parent accent override + included background, got %+v", sc.Theme)
	}

	badPath := writeTempFile(t, dir, "bad.yaml", `
theme:
  background: "not-hex"
beats:
  - card: {kind: title, title: Demo}
    duration: 2s
`)
	if _, err := Load(badPath); err == nil || !strings.Contains(err.Error(), "theme.background") {
		t.Fatalf("expected theme.background validation error, got %v", err)
	}
}

func loadViewport(t *testing.T, dir, yaml string) Viewport {
	t.Helper()
	sc, err := Load(writeTempFile(t, dir, "s.yaml", yaml))
	if err != nil {
		t.Fatal(err)
	}
	v, err := sc.Viewport()
	if err != nil {
		t.Fatal(err)
	}
	return v
}

func TestDeviceViewport(t *testing.T) {
	dir := t.TempDir()

	if v := loadViewport(t, dir, "url: http://localhost:3000\nbeats:\n  - duration: 1s\n"); v != DesktopViewport {
		t.Fatalf("no device: %+v, want %+v", v, DesktopViewport)
	}

	v := loadViewport(t, dir, "url: http://localhost:3000\ndevice: iPhone 15\nbeats:\n  - duration: 1s\n")
	if v.Width != 393 || v.Height != 659 || v.DeviceScaleFactor != 3 || !v.IsMobile || !v.HasTouch || !strings.Contains(v.UserAgent, "iPhone") {
		t.Fatalf("iPhone 15: %+v", v)
	}
	if w, h := v.VideoSize(); w != 1178 || h != 1976 {
		t.Fatalf("iPhone 15 video size %dx%d, want 1178x1976", w, h)
	}

	writeTempFile(t, dir, "phone.yaml", "device: Pixel 7\n")
	v = loadViewport(t, dir, `
url: http://localhost:3000
include: [phone.yaml]
beats:
  - duration: 1s
`)
	if v.Width != 412 || v.DeviceScaleFactor != 2.625 || !v.HasTouch {
		t.Fatalf("device from include: %+v", v)
	}
	if _, err := Load(writeTempFile(t, dir, "dup.yaml", "url: http://localhost:3000\ninclude: [phone.yaml]\ndeviceScaleFactor: 2\nbeats:\n  - duration: 1s\n")); err == nil ||
		!strings.Contains(err.Error(), "set in more than one file") {
		t.Fatalf("expected duplicate device error, got: %v", err)
	}
}

func TestDeviceOverrides(t *testing.T) {
	v := loadViewport(t, t.TempDir(), `
url: http://localhost:3000
device: iPhone 15
viewport: {width: 430, height: 932}
deviceScaleFactor: 2
hasTouch: false
userAgent: custom
beats:
  - do:
      - hover: {css: a}
`)
	if v.Width != 430 || v.Height != 932 || v.DeviceScaleFactor != 2 || !v.IsMobile || v.HasTouch || v.UserAgent != "custom" {
		t.Fatalf("overrides: %+v", v)
	}
}
