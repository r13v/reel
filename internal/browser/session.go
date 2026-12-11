package browser

import (
	"context"
	_ "embed"
	"encoding/json"
	"fmt"
	"net/url"
	"strings"
	"sync"
	"time"

	cdpbrowser "github.com/chromedp/cdproto/browser"
	"github.com/chromedp/cdproto/cdp"
	"github.com/chromedp/cdproto/input"
	"github.com/chromedp/cdproto/page"
	"github.com/chromedp/chromedp"
	"github.com/chromedp/chromedp/remote"

	"github.com/r13v/reel/internal/scene"
)

//go:embed overlay.js
var overlayJS string

// Options controls how Chrome is launched or attached.
type Options struct {
	Headless      bool
	Attach        bool
	ProfileDir    string
	HideSelectors []string
	Theme         scene.Theme
	Auth          *Auth // applied before the first navigation of a scene
}

// Session drives a single Chrome window/tab over CDP.
type Session struct {
	allocCancel   context.CancelFunc
	ctx           context.Context //nolint:containedctx // chromedp models the live CDP tab handle as a context.Context
	tabCancel     context.CancelFunc
	unlock        func()
	watch         *pageWatch
	baseURL       string
	hideSelectors []string
	theme         scene.Theme
	x             float64
	y             float64
	dragging      bool // the left button is held by a drag
	// tabs are the tabs of the scene in the order they opened; active is the one that s.ctx drives.
	tabs       []*tab
	active     *tab
	tabsMu     sync.Mutex
	clock      *clockState // nil when the scene has no clock
	auth       *Auth
	screencast *screencastRecorder // the running recorder, which follows tab switches
	// actionStart and prevActionStart are when the current and the previous action started.
	actionStart     time.Time
	prevActionStart time.Time
	closed          bool
}

// Open verifies Chrome, launches (or attaches to) Chrome, sizes contents to 1920x1080,
// and installs the cursor/ring/HUD overlay script.
func Open(ctx context.Context, opts Options) (*Session, error) {
	if _, err := CheckChrome(ctx); err != nil {
		return nil, err
	}

	var (
		allocCtx    context.Context
		allocCancel context.CancelFunc
		unlock      func()
	)
	// Decouple allocator lifecycle from caller ctx so SIGINT/cancellation still lets
	// chromedp.Cancel send Browser.close and flush cookies cleanly to disk.
	baseCtx := context.WithoutCancel(ctx)

	if opts.Attach {
		wsURL, err := ReadAttachURL()
		if err != nil {
			return nil, err
		}
		allocCtx, allocCancel = remote.NewAllocator(baseCtx, wsURL)
	} else {
		profileDir := opts.ProfileDir
		if profileDir == "" {
			var err error
			profileDir, err = DefaultProfileDir()
			if err != nil {
				return nil, err
			}
		}
		chromeBin, err := chromePath()
		if err != nil {
			return nil, err
		}
		unlock, err = AcquireProfileLock(profileDir)
		if err != nil {
			return nil, err
		}
		if err := disablePasswordManager(profileDir); err != nil {
			unlock()
			return nil, err
		}

		execOpts := append(chromedp.DefaultExecAllocatorOptions[:],
			chromedp.ExecPath(chromeBin),
			chromedp.UserDataDir(profileDir),
			chromedp.WindowSize(ViewportWidth, ViewportHeight),
			chromedp.Flag("hide-scrollbars", true),
		)
		if !opts.Headless {
			execOpts = append(execOpts, chromedp.VisibleWindow)
		}
		allocCtx, allocCancel = chromedp.NewExecAllocator(baseCtx, execOpts...)
	}

	tabCtx, tabCancel := chromedp.NewContext(allocCtx)
	first := &tab{ctx: tabCtx}
	s := &Session{
		tabs:          []*tab{first},
		active:        first,
		allocCancel:   allocCancel,
		ctx:           tabCtx,
		tabCancel:     tabCancel,
		unlock:        unlock,
		watch:         &pageWatch{},
		hideSelectors: append([]string(nil), opts.HideSelectors...),
		theme:         scene.DefaultTheme().Merge(opts.Theme),
		auth:          opts.Auth,
		x:             1200,
		y:             650,
	}

	cleanupOnErr := func(err error) (*Session, error) {
		_ = s.Close()
		return nil, err
	}

	// Ensure the target is initialized before Browser.getWindowForTarget.
	if err := chromedp.Do(tabCtx, chromedp.Navigate("about:blank")); err != nil {
		return cleanupOnErr(fmt.Errorf("initialize browser target: %w", err))
	}

	targetID := chromedp.FromContext(tabCtx).Target.TargetID
	win, err := callBrowser(tabCtx, cdpbrowser.GetWindowForTarget, cdpbrowser.GetWindowForTargetParams{
		TargetID: targetID,
	})
	if err != nil {
		return cleanupOnErr(fmt.Errorf("get Chrome window for target: %w", err))
	}
	// Chrome opens maximized when the screen is smaller than the window size, and it
	// resizes only windows in the normal state.
	if win.Bounds.WindowState != cdpbrowser.WindowStateNormal {
		if _, err := callBrowser(tabCtx, cdpbrowser.SetWindowBounds, cdpbrowser.SetWindowBoundsParams{
			WindowID: win.WindowID,
			Bounds:   &cdpbrowser.Bounds{WindowState: cdpbrowser.WindowStateNormal},
		}); err != nil {
			return cleanupOnErr(fmt.Errorf("restore Chrome window from %s state: %w", win.Bounds.WindowState, err))
		}
	}
	if _, err := callBrowser(tabCtx, cdpbrowser.SetContentsSize, cdpbrowser.SetContentsSizeParams{
		WindowID: win.WindowID,
		Width:    ViewportWidth,
		Height:   ViewportHeight,
	}); err != nil {
		return cleanupOnErr(fmt.Errorf("set Chrome contents size to %dx%d: %w", ViewportWidth, ViewportHeight, err))
	}

	first.id = targetID
	if err := s.prepareTab(s.active); err != nil {
		return cleanupOnErr(err)
	}
	if err := s.watchNewTabs(); err != nil {
		return cleanupOnErr(fmt.Errorf("watch new tabs: %w", err))
	}

	return s, nil
}

// overlayScript returns the source of the cursor/ring/HUD overlay with the hide selectors and the theme.
func (s *Session) overlayScript() (string, error) {
	var script strings.Builder
	if len(s.hideSelectors) > 0 {
		raw, err := json.Marshal(s.hideSelectors)
		if err != nil {
			return "", err
		}
		fmt.Fprintf(&script, "window.__demoHideSelectors = %s;\n", raw)
	} else {
		script.WriteString("window.__demoHideSelectors = [];\n")
	}
	themeRaw, err := json.Marshal(struct {
		Accent     string `json:"accent"`
		Background string `json:"background"`
		Text       string `json:"text"`
	}{
		Accent:     s.theme.Accent,
		Background: s.theme.Background,
		Text:       s.theme.Text,
	})
	if err != nil {
		return "", err
	}
	fmt.Fprintf(&script, "window.__demoTheme = %s;\n", themeRaw)
	script.WriteString(overlayJS)
	return script.String(), nil
}

// prepareTab sets up tab t before reel uses it: the overlay and the page clock for each new
// document, and the page watch.
func (s *Session) prepareTab(t *tab) error {
	script, err := s.overlayScript()
	if err != nil {
		return err
	}
	// A page CSP with a nonce or a hash in style-src blocks the overlay <style>, and the cursor,
	// the click ring, and the key HUD lose their styles. The bypass also applies to the tab of an
	// --attach session until reel closes it.
	if _, err := call(t.ctx, page.SetBypassCSP, page.SetBypassCSPParams{Enabled: true}); err != nil {
		return fmt.Errorf("bypass page CSP for the overlay: %w", err)
	}
	if _, err := call(t.ctx, page.AddScriptToEvaluateOnNewDocument, page.AddScriptToEvaluateOnNewDocumentParams{
		Source: script,
	}); err != nil {
		return fmt.Errorf("install cursor/HUD overlay script: %w", err)
	}
	if s.clock != nil {
		if err := s.addClockScript(t); err != nil {
			return err
		}
	}
	if err := s.startPageWatch(t.ctx); err != nil {
		return fmt.Errorf("watch page events: %w", err)
	}
	return nil
}

// SetTheme updates the active overlay theme (used for the keystroke HUD) on future and current documents.
func (s *Session) SetTheme(theme scene.Theme) error {
	s.theme = scene.DefaultTheme().Merge(theme)
	themeRaw, err := json.Marshal(struct {
		Accent     string `json:"accent"`
		Background string `json:"background"`
		Text       string `json:"text"`
	}{
		Accent:     s.theme.Accent,
		Background: s.theme.Background,
		Text:       s.theme.Text,
	})
	if err != nil {
		return err
	}
	_, err = run(s.ctx, cdpTimeout, "Runtime.evaluate", chromedp.Evaluate[any](
		fmt.Sprintf("window.__demoTheme = %s; if (window.__demoApplyTheme) window.__demoApplyTheme(window.__demoTheme);", themeRaw),
	))
	return err
}

// SetBaseURL sets the base URL used to resolve relative goto paths.
func (s *Session) SetBaseURL(raw string) {
	s.baseURL = raw
}

// bindContext returns a child of the live chromedp tab context that cancels when ctx cancels,
// without terminating the underlying browser session so Close can still flush cookies.
func (s *Session) bindContext(ctx context.Context) (context.Context, context.CancelFunc) {
	callCtx, cancel := context.WithCancel(s.ctx)
	stop := context.AfterFunc(ctx, cancel)
	return callCtx, func() {
		stop()
		cancel()
	}
}

// Navigate loads rawURL (resolving relative paths against baseURL), verifies the injected
// overlay script is active, applies hide selectors, and places the cursor.
func (s *Session) Navigate(ctx context.Context, rawURL string) error {
	target, err := s.resolveURL(rawURL)
	if err != nil {
		return err
	}
	callCtx, cancel := s.bindContext(ctx)
	defer cancel()
	if _, err := run(callCtx, longCDPTimeout, "Page.navigate", chromedp.Navigate(target)); err != nil {
		return fmt.Errorf("navigate to %s: %w", target, err)
	}
	if err := s.waitDocumentComplete(ctx); err != nil {
		return err
	}
	if err := s.verifyOverlay(); err != nil {
		return err
	}
	// Place cursor at its current position so it is immediately visible on screen.
	_, err = call(callCtx, input.DispatchMouseEvent, input.DispatchMouseEventParams{
		Type: input.DispatchMouseEventTypeMouseMoved,
		X:    s.x,
		Y:    s.y,
	})
	return err
}

func (s *Session) resolveURL(raw string) (string, error) {
	u, err := url.Parse(raw)
	if err != nil {
		return "", fmt.Errorf("invalid URL %q: %w", raw, err)
	}
	if u.IsAbs() {
		return raw, nil
	}
	if s.baseURL == "" {
		return "", fmt.Errorf("relative URL %q requires scene url", raw)
	}
	base, err := url.Parse(s.baseURL)
	if err != nil {
		return "", fmt.Errorf("invalid base URL %q: %w", s.baseURL, err)
	}
	return base.ResolveReference(u).String(), nil
}

func (s *Session) waitDocumentComplete(ctx context.Context) error {
	callCtx, cancel := s.bindContext(ctx)
	defer cancel()
	deadline := time.Now().Add(15 * time.Second)
	for {
		state, err := run(callCtx, cdpTimeout, "Runtime.evaluate", chromedp.Evaluate[string](`document.readyState`))
		if err == nil && (state == "complete" || state == "interactive") {
			return nil
		}
		if time.Now().After(deadline) {
			if err != nil {
				return fmt.Errorf("wait for page load: %w", err)
			}
			return fmt.Errorf("timed out waiting for page load (readyState=%q)", state)
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(50 * time.Millisecond):
		}
	}
}

func (s *Session) verifyOverlay() error {
	ok, err := run(s.ctx, cdpTimeout, "Runtime.evaluate", chromedp.Evaluate[bool](`(() => {
		if (window.__demoApplyHide) window.__demoApplyHide();
		const cur = document.getElementById('__cur');
		return window.__demoCursor === true && !!cur && getComputedStyle(cur).position === 'fixed';
	})()`))
	if err != nil {
		return fmt.Errorf("verify injected cursor overlay: %w", err)
	}
	if !ok {
		return fmt.Errorf("injected cursor overlay (window.__demoCursor) is not active or not styled after navigation")
	}
	return nil
}

// Close shuts Chrome (or the attached tab) down gracefully via chromedp.Cancel so cookies flush to disk.
func (s *Session) Close() error {
	if s.closed {
		return nil
	}
	s.closed = true

	s.tabsMu.Lock()
	tabs := append([]*tab(nil), s.tabs...)
	s.tabsMu.Unlock()
	// The first tab owns the browser, so it closes last.
	for _, t := range tabs[1:] {
		if t.cancel != nil {
			t.cancel()
		}
	}
	closeErr := closeBrowser(tabs[0].ctx)
	if s.tabCancel != nil {
		s.tabCancel()
	}
	if s.allocCancel != nil {
		s.allocCancel()
	}
	if s.unlock != nil {
		s.unlock()
	}
	return closeErr
}

// closeBrowser shuts the browser of a tab context down gracefully via chromedp.Cancel.
// A browser that never started has nothing to close, and chromedp.Cancel would take
// its allocation token, so the cancel func of the tab context would wait forever.
func closeBrowser(tabCtx context.Context) error {
	if chromedp.FromContext(tabCtx).Browser == nil {
		return nil
	}
	return chromedp.Cancel(tabCtx)
}

// OpenInteractive opens visible Chrome on profileDir for manual login/setup and waits
// until the user closes Chrome or ctx is cancelled.
func OpenInteractive(ctx context.Context, profileDir, startURL string) error {
	if _, err := CheckChrome(ctx); err != nil {
		return err
	}
	if profileDir == "" {
		var err error
		profileDir, err = DefaultProfileDir()
		if err != nil {
			return err
		}
	}
	chromeBin, err := chromePath()
	if err != nil {
		return err
	}
	unlock, err := AcquireProfileLock(profileDir)
	if err != nil {
		return err
	}
	defer unlock()
	if err := disablePasswordManager(profileDir); err != nil {
		return err
	}

	execOpts := append(chromedp.DefaultExecAllocatorOptions[:],
		chromedp.ExecPath(chromeBin),
		chromedp.UserDataDir(profileDir),
		chromedp.WindowSize(ViewportWidth, ViewportHeight),
		chromedp.VisibleWindow,
	)
	allocCtx, allocCancel := chromedp.NewExecAllocator(context.WithoutCancel(ctx), execOpts...)
	defer allocCancel()

	tabCtx, tabCancel := chromedp.NewContext(allocCtx)
	defer tabCancel()

	targetURL := startURL
	if targetURL == "" {
		targetURL = "about:blank"
	}
	if err := chromedp.Do(tabCtx, chromedp.Navigate(targetURL)); err != nil {
		_ = closeBrowser(tabCtx)
		return fmt.Errorf("open browser at %s: %w", targetURL, err)
	}

	ticker := time.NewTicker(300 * time.Millisecond)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return closeBrowser(tabCtx)
		case <-tabCtx.Done():
			return nil
		case <-ticker.C:
			if _, err := callBrowser(tabCtx, cdpbrowser.GetVersion, cdp.Empty{}); err != nil {
				return nil
			}
		}
	}
}
