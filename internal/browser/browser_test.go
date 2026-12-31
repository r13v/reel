package browser

import (
	"context"
	"fmt"
	"image/jpeg"
	"image/png"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/chromedp/chromedp"

	"github.com/r13v/reel/internal/media"
	"github.com/r13v/reel/internal/scene"
)

func TestCheckChromeAndVersionParsing(t *testing.T) {
	if _, err := CheckChrome(context.Background()); err != nil {
		t.Fatalf("CheckChrome failed: %v", err)
	}

	if major, err := parseChromeMajor("Google Chrome 158.0.8127.109"); err != nil || major != 158 {
		t.Fatalf("parseChromeMajor got %d, %v", major, err)
	}
	if major, err := parseChromeMajor("Chromium 156.0.8078.129 built on Debian GNU/Linux 13 (trixie)"); err != nil || major != 156 {
		t.Fatalf("parseChromeMajor(Chromium) got %d, %v", major, err)
	}
	if _, err := parseChromeMajor("not a version"); err == nil {
		t.Fatal("expected error for malformed version")
	}

	if !supportedPlatform("darwin", "arm64") || !supportedPlatform("linux", "amd64") || !supportedPlatform("linux", "arm64") {
		t.Fatal("expected darwin/arm64, linux/amd64, linux/arm64 to be supported")
	}
	if supportedPlatform("windows", "amd64") || supportedPlatform("darwin", "amd64") {
		t.Fatal("expected unsupported platforms to return false")
	}

	if p := attachPortFile("/tmp/home"); !strings.HasSuffix(p, "DevToolsActivePort") {
		t.Fatalf("unexpected attachPortFile: %q", p)
	}

	t.Setenv("REEL_CHROME_PATH", "/nonexistent/reel-chrome")
	if _, err := chromePath(); err == nil {
		t.Fatal("expected missing REEL_CHROME_PATH to fail")
	}

	fakeChrome := filepath.Join(t.TempDir(), "chrome")
	if err := os.WriteFile(fakeChrome, []byte("#!/bin/sh\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("REEL_CHROME_PATH", fakeChrome)
	if got, err := chromePath(); err != nil || got != fakeChrome {
		t.Fatalf("chromePath() with REEL_CHROME_PATH = %q, %v; want %q", got, err, fakeChrome)
	}
}

func TestProfileLockAndAttachURL(t *testing.T) {
	dir := t.TempDir()
	unlock, err := AcquireProfileLock(dir)
	if err != nil {
		t.Fatalf("first AcquireProfileLock failed: %v", err)
	}
	if _, err := AcquireProfileLock(dir); err == nil {
		t.Fatal("expected second AcquireProfileLock to fail while first holds lock")
	}
	unlock()

	unlock2, err := AcquireProfileLock(dir)
	if err != nil {
		t.Fatalf("AcquireProfileLock after release failed: %v", err)
	}
	unlock2()

	singleton := filepath.Join(dir, "SingletonLock")
	if err := os.Symlink("testhost-"+strconv.Itoa(os.Getpid()), singleton); err != nil {
		t.Fatal(err)
	}
	if _, err := AcquireProfileLock(dir); err == nil || !strings.Contains(err.Error(), "already in use") {
		t.Fatalf("expected live SingletonLock error, got %v", err)
	}
	_ = os.Remove(singleton)

	if err := os.Symlink("testhost-9999999", singleton); err != nil {
		t.Fatal(err)
	}
	unlock3, err := AcquireProfileLock(dir)
	if err != nil {
		t.Fatalf("stale SingletonLock should not block: %v", err)
	}
	unlock3()

	portFile := filepath.Join(t.TempDir(), "DevToolsActivePort")
	if _, err := readAttachURLFrom(portFile); err == nil || !strings.Contains(err.Error(), "chrome://inspect/#remote-debugging") {
		t.Fatalf("expected helpful attach error, got %v", err)
	}
	if err := os.WriteFile(portFile, []byte("9222\n/devtools/browser/abc-123\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	ws, err := readAttachURLFrom(portFile)
	if err != nil || ws != "ws://127.0.0.1:9222/devtools/browser/abc-123" {
		t.Fatalf("unexpected attach URL: %q, %v", ws, err)
	}
}

func TestProfileStatusReadOnly(t *testing.T) {
	missingDir := filepath.Join(t.TempDir(), "not-created")
	if got := ProfileStatus(missingDir); got != "not created yet" {
		t.Fatalf("expected 'not created yet', got %q", got)
	}
	if _, err := os.Stat(missingDir); !os.IsNotExist(err) {
		t.Fatalf("ProfileStatus must not create missing profile dir, stat err=%v", err)
	}

	dir := t.TempDir()
	if got := ProfileStatus(dir); got != "ready" {
		t.Fatalf("expected 'ready' for existing empty dir, got %q", got)
	}
	if _, err := os.Stat(filepath.Join(dir, ".reel.lock")); !os.IsNotExist(err) {
		t.Fatalf("ProfileStatus must not create .reel.lock, stat err=%v", err)
	}

	unlock, err := AcquireProfileLock(dir)
	if err != nil {
		t.Fatalf("AcquireProfileLock failed: %v", err)
	}
	if got := ProfileStatus(dir); got != "locked" {
		unlock()
		t.Fatalf("expected 'locked' while flock held, got %q", got)
	}
	unlock()
	if got := ProfileStatus(dir); got != "ready" {
		t.Fatalf("expected 'ready' after unlock, got %q", got)
	}
}

func TestTargetlessCalloutPosition(t *testing.T) {
	if !strings.Contains(computeCalloutPosition(nil, "left", 1920, 1080), "left: 56px") {
		t.Fatalf("expected left targetless callout positioning")
	}
	if !strings.Contains(computeCalloutPosition(nil, "right", 1920, 1080), "right: 56px") {
		t.Fatalf("expected right targetless callout positioning")
	}
}

func TestHeadlessIntegrationLocatorsActionsScreencastAndSlides(t *testing.T) {
	appHTML, err := os.ReadFile(filepath.Join("..", "..", "examples", "saved-views", "app.html"))
	if err != nil {
		t.Fatalf("read examples/saved-views/app.html: %v", err)
	}

	extraPage := `<!doctype html><html><body>
		<div class="dev-banner">DEV TOOLBAR</div>
		<section data-testid="card-1"><button>Go</button></section>
		<section data-testid="card-2"><button>Go</button></section>
		<label for="status">Priority</label>
		<select id="status"><option value="low">Low</option><option value="high">High</option></select>
		<input id="fileup" type="file" data-testid="uploader">
		<input id="edit" value="prefilled">
		<div id="keylog"></div>
		<div id="box" style="height:100px;overflow:auto"><div style="height:3000px"></div><p id="deep">deep</p></div>
		<div style="height:5000px"></div>
		<script>const keys = []; for (const t of ["keydown", "keypress", "keyup"]) addEventListener(t, (e) => { keys.push(t + ":" + e.key); document.getElementById("keylog").textContent = keys.join(" "); });</script>
	</body></html>`

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		if r.URL.Path == "/extra" {
			_, _ = w.Write([]byte(extraPage))
			return
		}
		_, _ = w.Write(appHTML)
	}))
	defer srv.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()

	profileDir := filepath.Join(t.TempDir(), "profile")
	sess, err := Open(ctx, Options{
		Headless:      true,
		ProfileDir:    profileDir,
		HideSelectors: []string{".dev-banner"},
	})
	if err != nil {
		t.Fatalf("Open headless session failed: %v", err)
	}
	defer func() {
		if err := sess.Close(); err != nil {
			t.Errorf("Close failed: %v", err)
		}
	}()

	verifyExtraPageLocatorsAndActions(ctx, t, sess, srv.URL+"/extra")
	verifyKeyboardAndScroll(ctx, t, sess)
	verifyRecordSavedViews(ctx, t, sess, srv.URL+"/")
	verifySlideAndOverlayRendering(ctx, t, sess)
}

func verifyExtraPageLocatorsAndActions(ctx context.Context, t *testing.T, sess *Session, pageURL string) {
	t.Helper()
	if err := sess.Navigate(ctx, pageURL); err != nil {
		t.Fatalf("Navigate /extra failed: %v", err)
	}
	if _, err := sess.Resolve(ctx, scene.Locator{Text: "DEV TOOLBAR"}); err == nil {
		t.Fatal("expected hidden .dev-banner not to match locator")
	}
	if _, err := sess.Resolve(ctx, scene.Locator{Role: "button", Name: "Go"}); err == nil || !strings.Contains(err.Error(), "matched 2 visible elements") {
		t.Fatalf("expected multi-match error with candidate count, got: %v", err)
	}

	el, err := sess.Resolve(ctx, scene.Locator{
		Within: &scene.Locator{TestID: "card-2"},
		Role:   "button",
		Name:   "Go",
	})
	if err != nil {
		t.Fatalf("within + role/name failed: %v", err)
	}
	sess.Release(el)

	nth2 := 2
	el, err = sess.Resolve(ctx, scene.Locator{CSS: "button", Nth: &nth2})
	if err != nil {
		t.Fatalf("nth=2 failed: %v", err)
	}
	sess.Release(el)

	wantHigh := "high"
	if err := sess.RunAction(ctx, scene.Action{Select: &scene.SelectAction{
		In:    scene.Locator{Label: "Priority"},
		Label: "High",
	}}, ActionHooks{}); err != nil {
		t.Fatalf("select failed: %v", err)
	}
	if err := sess.RunAction(ctx, scene.Action{Expect: &scene.ExpectAction{
		Locator: scene.Locator{Label: "Priority"},
		Value:   &wantHigh,
	}}, ActionHooks{}); err != nil {
		t.Fatalf("expect select value failed: %v", err)
	}

	sampleFile := filepath.Join(t.TempDir(), "hello.txt")
	if err := os.WriteFile(sampleFile, []byte("ok"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := sess.RunAction(ctx, scene.Action{Upload: &scene.UploadAction{
		Into:  scene.Locator{TestID: "uploader"},
		Files: []string{sampleFile},
	}}, ActionHooks{}); err != nil {
		t.Fatalf("upload failed: %v", err)
	}

	if err := sess.RunAction(ctx, scene.Action{JS: `document.title = "js-ok"`}, ActionHooks{}); err != nil {
		t.Fatalf("js action failed: %v", err)
	}
}

func verifyKeyHUD(ctx context.Context, t *testing.T, sess *Session) {
	t.Helper()
	callCtx, cancel := sess.bindContext(ctx)
	defer cancel()
	const watch = `(() => {
		const h = __demoOverlay.getElementById("__hud");
		h.style.transition = "none";
		window.hudShown = [];
		new MutationObserver(() => {
			if (!h.classList.contains("show")) return;
			const r = h.getBoundingClientRect();
			hudShown.push(h.textContent + " " + r.top + " " + (r.left + r.right - innerWidth));
		}).observe(h, { attributeFilter: ["class"] });
	})()`
	if _, err := chromedp.Run(callCtx, chromedp.Evaluate[any](watch)); err != nil {
		t.Fatal(err)
	}
	if err := sess.PressKey(ctx, "Escape", true); err != nil {
		t.Fatalf("press Escape failed: %v", err)
	}
	if err := sess.RunAction(ctx, scene.Action{Expect: &scene.ExpectAction{
		Locator: scene.Locator{Text: "keydown:Escape keyup:Escape"},
	}}, ActionHooks{}); err != nil {
		t.Fatalf("expect Escape key events failed: %v", err)
	}
	if err := sess.RunAction(ctx, scene.Action{Key: "Escape", HUD: new(bool)}, ActionHooks{}); err != nil {
		t.Fatalf("press Escape with hud: false failed: %v", err)
	}
	got, err := chromedp.Run(callCtx, chromedp.Evaluate[string](`hudShown.join("|")`))
	if err != nil {
		t.Fatal(err)
	}
	if got != "Esc 44 0" {
		t.Fatalf("HUD shown = %q, want once, 44px from the top and centered, and not for the key with hud: false", got)
	}
}

func verifyKeyboardAndScroll(ctx context.Context, t *testing.T, sess *Session) {
	t.Helper()
	verifyKeyHUD(ctx, t, sess)
	moveStart := time.Now()
	if err := sess.MoveTo(ctx, 400, 300, 200*time.Millisecond); err != nil {
		t.Fatalf("move after Escape failed: %v", err)
	}
	if d := time.Since(moveStart); d > 2*time.Second {
		t.Fatalf("mouse move after Escape took %v, want < 2s", d)
	}

	selectAll := "Ctrl+A"
	if runtime.GOOS == "darwin" {
		selectAll = "Cmd+A"
	}
	wantReplaced := "x"
	for _, a := range []scene.Action{
		{Click: &scene.PointerAction{Locator: scene.Locator{CSS: "#edit"}}},
		{Key: selectAll},
		{Key: "x"},
		{Expect: &scene.ExpectAction{Locator: scene.Locator{CSS: "#edit"}, Value: &wantReplaced}},
	} {
		if err := sess.RunAction(ctx, a, ActionHooks{}); err != nil {
			t.Fatalf("%s then x: %v", selectAll, err)
		}
	}

	scrollPositions := func() string {
		t.Helper()
		pos, err := chromedp.Run(sess.ctx, chromedp.Evaluate[string](`scrollY + "/" + document.getElementById("box").scrollTop`))
		if err != nil {
			t.Fatalf("read scroll positions: %v", err)
		}
		return pos
	}
	assertScrollSettled := func(name string, action scene.ScrollAction) {
		t.Helper()
		if err := sess.RunAction(ctx, scene.Action{Scroll: &action}, ActionHooks{}); err != nil {
			t.Fatalf("%s failed: %v", name, err)
		}
		got := scrollPositions()
		if err := sleepCtx(ctx, 500*time.Millisecond); err != nil {
			t.Fatal(err)
		}
		if later := scrollPositions(); later != got {
			t.Fatalf("%s returned while still scrolling: %s, then %s", name, got, later)
		}
	}
	assertScrollSettled("scroll window down", scene.ScrollAction{Y: 4000})
	assertScrollSettled("scroll window up", scene.ScrollAction{Y: -4000})
	assertScrollSettled("scroll into view", scene.ScrollAction{Target: &scene.Locator{CSS: "#deep"}})
	if pos := scrollPositions(); pos == "0/0" {
		t.Fatalf("scroll into view did not move the box: %s", pos)
	}
}

func verifyRecordSavedViews(ctx context.Context, t *testing.T, sess *Session, baseURL string) {
	t.Helper()
	sc := &scene.Scene{
		URL: baseURL,
		Beats: []scene.Beat{
			{Say: "Before.", Chapter: "Before"},
			{
				Say: "Filter open tasks.",
				Do: []scene.Action{
					{Click: &scene.PointerAction{Locator: scene.Locator{Role: "button", Name: "Open only"}}},
					{Wait: &scene.WaitAction{Locator: scene.Locator{Text: "3 tasks · Open only"}}},
				},
				Camera: &scene.Camera{Zoom: &scene.Zoom{Locator: scene.Locator{CSS: "#count"}}},
			},
			{
				Say:     "Save view.",
				Chapter: "Save view",
				Do: []scene.Action{
					{Click: &scene.PointerAction{Locator: scene.Locator{Role: "button", Name: "Save view"}}},
					{Type: &scene.TypeAction{Into: scene.Locator{Label: "View name"}, Text: "Open work"}},
					{Key: "Tab"},
					{Key: "Tab"},
					{Key: "Enter"},
					{Expect: &scene.ExpectAction{Locator: scene.Locator{Text: "Open work"}}},
					{Expect: &scene.ExpectAction{Locator: scene.Locator{Within: &scene.Locator{CSS: "dialog"}, Role: "button", Name: "Save"}, Hidden: true}},
					{Skip: []scene.Action{{Pause: &scene.Duration{Duration: 600 * time.Millisecond}}}},
				},
			},
		},
	}

	framesDir := filepath.Join(t.TempDir(), "frames")
	durs := []time.Duration{500 * time.Millisecond, 1200 * time.Millisecond, 1500 * time.Millisecond}
	caps, err := sess.RecordScene(ctx, sc, durs, framesDir)
	if err != nil {
		t.Fatalf("RecordScene failed: %v", err)
	}
	if len(caps) != 3 {
		t.Fatalf("expected 3 beat captures, got %d", len(caps))
	}
	for i, c := range caps {
		if len(c.Frames) == 0 {
			t.Fatalf("beat %d captured 0 frames", i)
		}
		f, err := os.Open(c.Frames[0].Path)
		if err != nil {
			t.Fatalf("open frame %s: %v", c.Frames[0].Path, err)
		}
		cfg, err := jpeg.DecodeConfig(f)
		_ = f.Close()
		if err != nil {
			t.Fatalf("decode JPEG %s: %v", c.Frames[0].Path, err)
		}
		if cfg.Width != 1920 || cfg.Height != 1080 {
			t.Fatalf("beat %d frame size = %dx%d, want %dx%d", i, cfg.Width, cfg.Height, 1920, 1080)
		}
	}
	if caps[1].ZoomRect == nil || caps[1].ZoomRect.W <= 0 || caps[1].ZoomRect.H <= 0 {
		t.Fatalf("expected valid ZoomRect on beat 1, got %+v", caps[1].ZoomRect)
	}
}

func verifySlideAndOverlayRendering(ctx context.Context, t *testing.T, sess *Session) {
	t.Helper()
	cardPath := filepath.Join(t.TempDir(), "title.png")
	if err := sess.RenderCard(ctx, scene.Card{Kind: "title", Title: "Saved Views", Subtitle: "PR #42"}, scene.DefaultTheme(), cardPath); err != nil {
		t.Fatalf("RenderCard failed: %v", err)
	}
	assert1080pPNG(t, cardPath)

	repoDir := initTempGitRepo(t)
	subDir := filepath.Join(repoDir, "scenes", "demo")
	if err := os.MkdirAll(subDir, 0o755); err != nil {
		t.Fatal(err)
	}
	diffPath := filepath.Join(t.TempDir(), "diff.png")
	if err := sess.RenderDiff(ctx, subDir, scene.Diff{
		Path:  "hello.go",
		Base:  "HEAD~1",
		Head:  "HEAD",
		Title: "Filter open tasks",
	}, scene.DefaultTheme(), diffPath); err != nil {
		t.Fatalf("RenderDiff (subdir modified) failed: %v", err)
	}
	assert1080pPNG(t, diffPath)

	addedDiffPath := filepath.Join(t.TempDir(), "diff-added.png")
	if err := sess.RenderDiff(ctx, subDir, scene.Diff{
		Path: "added.go",
		Base: "HEAD~1",
		Head: "HEAD",
	}, scene.DefaultTheme(), addedDiffPath); err != nil {
		t.Fatalf("RenderDiff (newly added file) failed: %v", err)
	}
	assert1080pPNG(t, addedDiffPath)

	if err := sess.RenderDiff(ctx, subDir, scene.Diff{Path: "long.txt", Base: "HEAD~1", Head: "HEAD"}, scene.DefaultTheme(), filepath.Join(t.TempDir(), "diff-long.png")); err != nil {
		t.Fatalf("RenderDiff (long file) failed: %v", err)
	}
	type slideLines struct {
		Shown int
		More  string
		Fits  bool
	}
	callCtx, cancelCall := sess.bindContext(ctx)
	defer cancelCall()
	got, err := run(callCtx, cdpTimeout, "Runtime.evaluate", chromedp.Evaluate[slideLines](`(() => {
		const more = document.querySelector('.more'), code = document.querySelector('.code');
		return {
			Shown: document.querySelectorAll('.line:not(.more)').length,
			More: more.textContent,
			Fits: more.getBoundingClientRect().bottom <= code.getBoundingClientRect().bottom,
		};
	})()`))
	if err != nil {
		t.Fatal(err)
	}
	if want := fmt.Sprintf("… %d more lines", 62-got.Shown); got.Shown < 10 || got.More != want || !got.Fits {
		t.Fatalf("long diff slide: %+v, want note %q inside the code box", got, want)
	}

	overlayPath := filepath.Join(t.TempDir(), "overlay.png")
	if err := sess.RenderCameraOverlay(ctx, nil, &media.Rect{X: 400, Y: 400, W: 200, H: 60}, scene.DefaultTheme(), overlayPath); err != nil {
		t.Fatalf("RenderCameraOverlay failed: %v", err)
	}
	assert1080pPNG(t, overlayPath)
	of, err := os.Open(overlayPath)
	if err != nil {
		t.Fatal(err)
	}
	oimg, err := png.Decode(of)
	_ = of.Close()
	if err != nil {
		t.Fatal(err)
	}
	_, _, _, a := oimg.At(0, 0).RGBA()
	if a != 0 {
		t.Fatalf("expected transparent overlay background at (0,0), got alpha=%d", a)
	}
}

func assert1080pPNG(t *testing.T, path string) {
	t.Helper()
	f, err := os.Open(path)
	if err != nil {
		t.Fatalf("open PNG %s: %v", path, err)
	}
	defer f.Close()
	cfg, err := png.DecodeConfig(f)
	if err != nil {
		t.Fatalf("decode PNG %s: %v", path, err)
	}
	if cfg.Width != 1920 || cfg.Height != 1080 {
		t.Fatalf("PNG %s size = %dx%d, want %dx%d", path, cfg.Width, cfg.Height, 1920, 1080)
	}
}

func TestReadDiff(t *testing.T) {
	dir := initTempGitRepo(t)
	if err := CheckDiff(context.Background(), dir, scene.Diff{Path: "hello.go", Base: "HEAD", Head: "HEAD"}); err == nil || !strings.Contains(err.Error(), "hello.go has no differences between HEAD and HEAD") {
		t.Fatalf("empty diff: got %v", err)
	}

	got := parseDiff("diff --git a/q.sql b/q.sql\nindex 1..2 100644\n--- a/q.sql\n+++ b/q.sql\n@@ -1,2 +1,2 @@\n--- old comment\n+++ counter\n select 1\ndiff --git a/r b/r\n--- a/r\n+++ b/r\n@@ -1 +1 @@\n-x\n")
	want := []diffLine{{"hunk", "@@ -1,2 +1,2 @@"}, {"del", "--- old comment"}, {"add", "+++ counter"}, {"ctx", " select 1"}, {"hunk", "@@ -1 +1 @@"}, {"del", "-x"}}
	if !slices.Equal(got, want) {
		t.Fatalf("parseDiff: got %q, want %q", got, want)
	}
}

func initTempGitRepo(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	runGit := func(args ...string) {
		t.Helper()
		cmd := exec.Command("git", append([]string{"-C", dir}, args...)...)
		cmd.Env = append(os.Environ(),
			"GIT_AUTHOR_NAME=Test",
			"GIT_AUTHOR_EMAIL=test@example.com",
			"GIT_COMMITTER_NAME=Test",
			"GIT_COMMITTER_EMAIL=test@example.com",
		)
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v failed: %v\n%s", args, err, string(out))
		}
	}
	runGit("init")
	if err := os.WriteFile(filepath.Join(dir, "hello.go"), []byte("package main\n\nfunc main() {\n\tprintln(\"before\")\n}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	runGit("add", "hello.go")
	runGit("commit", "-m", "initial")
	if err := os.WriteFile(filepath.Join(dir, "hello.go"), []byte("package main\n\nfunc main() {\n\tprintln(\"after\")\n}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "added.go"), []byte("package main\n\nfunc added() {}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "long.txt"), []byte(strings.Repeat("line\n", 60)), 0o644); err != nil {
		t.Fatal(err)
	}
	runGit("add", "hello.go", "added.go", "long.txt")
	runGit("commit", "-m", "update")
	return dir
}

func TestCloseReturnsWhenChromeNeverStarted(t *testing.T) {
	notExecutable := filepath.Join(t.TempDir(), "chrome")
	if err := os.WriteFile(notExecutable, []byte("not a binary"), 0o644); err != nil {
		t.Fatal(err)
	}
	allocCtx, allocCancel := chromedp.NewExecAllocator(context.Background(), chromedp.ExecPath(notExecutable))
	tabCtx, tabCancel := chromedp.NewContext(allocCtx)
	if err := chromedp.Do(tabCtx, chromedp.Navigate("about:blank")); err == nil {
		t.Fatal("Chrome started from a file that is not executable")
	}
	s := &Session{ctx: tabCtx, tabs: []*tab{{ctx: tabCtx}}, tabCancel: tabCancel, allocCancel: allocCancel}

	done := make(chan error, 1)
	go func() { done <- s.Close() }()
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("Close: %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("Close did not return within 5s for a browser that never started")
	}
}

func TestMacEditingCommand(t *testing.T) {
	cases := map[string]string{
		"Cmd+A":       "selectAll",
		"Cmd+Z":       "undo",
		"Cmd+Shift+z": "redo",
		"Cmd+Shift+Z": "redo",
		"Cmd+Shift+A": "",
		"Ctrl+A":      "",
		"Cmd+Alt+Z":   "",
	}
	for spec, want := range cases {
		kd, err := scene.ParseKeyChord(spec)
		if err != nil {
			t.Fatal(err)
		}
		if got := macEditingCommand(kd); got != want {
			t.Errorf("macEditingCommand(%q) = %q, want %q", spec, got, want)
		}
	}
}

func TestCalloutInNarrowViewport(t *testing.T) {
	const vw, vh = 393.0, 659.0
	pill := vw - 112
	leftRe := regexp.MustCompile(`left: (-?\d+)px`)
	for _, pos := range []string{"top", "bottom", "left", "right", "top-left", "top-right", "bottom-left", "bottom-right"} {
		for _, target := range []*media.Rect{{X: 4, Y: 300, W: 60, H: 30}, {X: 330, Y: 300, W: 60, H: 30}} {
			css := computeCalloutPosition(target, pos, vw, vh)
			m := leftRe.FindStringSubmatch(css)
			if m == nil {
				t.Fatalf("%s: no left in %q", pos, css)
			}
			left, _ := strconv.ParseFloat(m[1], 64)
			switch {
			case strings.Contains(css, "translate(-100%") || strings.Contains(css, "translateX(-100%"):
				left -= pill
			case strings.Contains(css, "translate(-50%") || strings.Contains(css, "translateX(-50%"):
				left -= pill / 2
			}
			if left < 0 || left+pill > vw {
				t.Errorf("%s, target x %.0f: pill spans %.0f..%.0f, outside 0..%.0f (%s)", pos, target.X, left, left+pill, vw, css)
			}
		}
	}
}
