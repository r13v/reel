package browser

import (
	"context"
	"encoding/json"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"github.com/chromedp/cdproto/cdp"
	"github.com/chromedp/cdproto/dom"
	"github.com/chromedp/cdproto/input"
	"github.com/chromedp/cdproto/page"
	cdpruntime "github.com/chromedp/cdproto/runtime"
	"github.com/chromedp/chromedp"

	"github.com/r13v/reel/internal/scene"
)

// ActionHooks lets capture pause/resume frame collection around skip blocks.
type ActionHooks struct {
	OnSkipStart func()
	OnSkipEnd   func()
}

// RunAction executes a single scene.Action in the active session. An unexpected native
// dialog that opened during the action fails it.
func (s *Session) RunAction(ctx context.Context, a scene.Action, hooks ActionHooks) error {
	s.prevActionStart, s.actionStart = s.actionStart, time.Now()
	return s.checkDialog(s.runAction(ctx, a, hooks))
}

func (s *Session) runAction(ctx context.Context, a scene.Action, hooks ActionHooks) error {
	switch {
	case a.Goto != "":
		return s.Navigate(ctx, a.Goto)
	case a.Back != nil:
		return s.goBack(ctx)
	case a.Reload != nil:
		return s.reload(ctx)
	case a.Wait != nil:
		return s.runWait(ctx, *a.Wait)
	case a.Clock != nil:
		return s.runClock(ctx, *a.Clock)
	case a.Tab != nil:
		return s.runTab(ctx, *a.Tab)
	case a.Pause != nil:
		return sleepCtx(ctx, a.Pause.Duration)
	case a.Expect != nil:
		return s.runExpect(ctx, *a.Expect)
	case len(a.Skip) > 0:
		return s.runSkip(ctx, a.Skip, hooks)
	case a.JS != "":
		return s.runJS(ctx, a.JS)
	case a.Dialog != nil:
		s.watch.armDialog(*a.Dialog)
		return nil
	default:
		return s.runInputAction(ctx, a)
	}
}

func (s *Session) runInputAction(ctx context.Context, a scene.Action) error {
	switch {
	case a.Click != nil:
		return s.click(ctx, *a.Click, 1, a.HUD == nil)
	case a.DblClick != nil:
		return s.click(ctx, *a.DblClick, 2, a.HUD == nil)
	case a.Hover != nil:
		return s.hover(ctx, *a.Hover)
	case a.Move != nil:
		return s.MoveTo(ctx, *a.Move.X, *a.Move.Y, 0)
	case a.Type != nil:
		return s.runType(ctx, *a.Type)
	case a.Fill != nil:
		return s.runFill(ctx, *a.Fill)
	case a.Check != nil:
		return s.runCheck(ctx, *a.Check, true)
	case a.Uncheck != nil:
		return s.runCheck(ctx, *a.Uncheck, false)
	case a.Key != "":
		return s.PressKey(ctx, a.Key, a.HUD == nil)
	case a.Select != nil:
		return s.runSelect(ctx, *a.Select)
	case a.Drag != nil:
		return s.runDrag(ctx, *a.Drag)
	case a.Scroll != nil:
		return s.runScroll(ctx, *a.Scroll)
	case a.Wheel != nil:
		return s.runWheel(ctx, *a.Wheel)
	case a.Upload != nil:
		return s.runUpload(ctx, *a.Upload)
	default:
		return fmt.Errorf("empty action")
	}
}

func (s *Session) runSkip(ctx context.Context, actions []scene.Action, hooks ActionHooks) error {
	if hooks.OnSkipStart != nil {
		hooks.OnSkipStart()
	}
	defer func() {
		if hooks.OnSkipEnd != nil {
			hooks.OnSkipEnd()
		}
	}()
	for i, sub := range actions {
		if err := s.RunAction(ctx, sub, ActionHooks{}); err != nil {
			return fmt.Errorf("skip[%d]: %w", i, err)
		}
	}
	return nil
}

func (s *Session) goBack(ctx context.Context) error {
	callCtx, cancel := s.bindContext(ctx)
	defer cancel()
	hist, err := call(callCtx, page.GetNavigationHistory, cdp.Empty{})
	if err != nil {
		return fmt.Errorf("get navigation history: %w", err)
	}
	if hist.CurrentIndex <= 0 {
		return fmt.Errorf("cannot go back: no previous history entry")
	}
	entry := hist.Entries[hist.CurrentIndex-1]
	if _, err := call(callCtx, page.NavigateToHistoryEntry, page.NavigateToHistoryEntryParams{
		EntryID: entry.ID,
	}); err != nil {
		return fmt.Errorf("navigate back: %w", err)
	}
	if err := s.waitDocumentComplete(ctx); err != nil {
		return err
	}
	return s.verifyOverlay()
}

func (s *Session) reload(ctx context.Context) error {
	callCtx, cancel := s.bindContext(ctx)
	defer cancel()
	if _, err := call(callCtx, page.Reload, page.ReloadParams{}); err != nil {
		return fmt.Errorf("reload page: %w", err)
	}
	if err := sleepCtx(ctx, 100*time.Millisecond); err != nil {
		return err
	}
	if err := s.waitDocumentComplete(ctx); err != nil {
		return err
	}
	return s.verifyOverlay()
}

func (s *Session) runType(ctx context.Context, t scene.TypeAction) error {
	el, err := s.waitActionable(ctx, t.Into, actionChecks{})
	if err != nil {
		return err
	}
	callCtx, cancel := s.bindContext(ctx)
	defer cancel()
	byValue := true
	res, err := call(callCtx, cdpruntime.CallFunctionOn, cdpruntime.CallFunctionOnParams{
		ObjectID:            el.ObjectID,
		FunctionDeclaration: `function() {` + jsPicker + ` return !!picker(this); }`,
		ReturnByValue:       &byValue,
	})
	s.Release(el)
	if err == nil && res.ExceptionDetails != nil {
		err = fmt.Errorf("%s", exceptionText(res.ExceptionDetails))
	}
	if err != nil {
		return fmt.Errorf("type: %w", err)
	}
	if string(res.Result.Value) == "true" {
		return fmt.Errorf("type: %s has a picker in place of text; use fill", formatLocator(t.Into))
	}
	if err := s.click(ctx, scene.PointerAction{Locator: t.Into}, 1, false); err != nil {
		return err
	}
	if t.Clear {
		if err := s.clearField(ctx, t.Into); err != nil {
			return err
		}
	}
	delay := 55 * time.Millisecond
	if t.Delay != nil {
		delay = t.Delay.Duration
	}
	for _, r := range t.Text {
		if _, err := call(callCtx, input.InsertText, input.InsertTextParams{
			Text: string(r),
		}); err != nil {
			return fmt.Errorf("insert text: %w", err)
		}
		if err := sleepCtx(ctx, delay); err != nil {
			return err
		}
	}
	return nil
}

// PressKey dispatches a key or chord via CDP. With hud set, it also shows the chord on the key HUD.
func (s *Session) PressKey(ctx context.Context, spec string, hud bool) error {
	kd, err := scene.ParseKeyChord(spec)
	if err != nil {
		return err
	}

	callCtx, cancel := s.bindContext(ctx)
	defer cancel()

	// Show keystroke HUD on screen before dispatching so it's captured in video.
	if err := s.showKeyHUD(callCtx, kd.HUD, hud); err != nil {
		return err
	}
	if err := sleepCtx(ctx, 60*time.Millisecond); err != nil {
		return err
	}

	downType := input.DispatchKeyEventTypeRawKeyDown
	if kd.Text != "" && kd.Modifiers == 0 {
		downType = input.DispatchKeyEventTypeKeyDown
	}
	down := input.DispatchKeyEventParams{
		Type:                  downType,
		Modifiers:             kd.Modifiers,
		Key:                   kd.Key,
		Code:                  kd.Code,
		WindowsVirtualKeyCode: kd.VK,
		Text:                  kd.Text,
		UnmodifiedText:        kd.Text,
		Commands:              editingCommands(kd),
	}
	if _, err := call(callCtx, input.DispatchKeyEvent, down); err != nil {
		return fmt.Errorf("keyDown %q: %w", spec, err)
	}
	up := input.DispatchKeyEventParams{
		Type:                  input.DispatchKeyEventTypeKeyUp,
		Modifiers:             kd.Modifiers,
		Key:                   kd.Key,
		Code:                  kd.Code,
		WindowsVirtualKeyCode: kd.VK,
	}
	if _, err := call(callCtx, input.DispatchKeyEvent, up); err != nil {
		return fmt.Errorf("keyUp %q: %w", spec, err)
	}
	return sleepCtx(ctx, 220*time.Millisecond)
}

// macEditingCommands maps Cmd chords to the editing commands they run on macOS.
// Chrome on macOS runs these shortcuts through the OS key bindings, which a synthetic
// CDP key event never reaches, so the event must name the command itself.
var macEditingCommands = map[macChord]string{
	{"KeyA", false}: "selectAll",
	{"KeyC", false}: "copy",
	{"KeyX", false}: "cut",
	{"KeyV", false}: "paste",
	{"KeyZ", false}: "undo",
	{"KeyZ", true}:  "redo",
}

type macChord struct {
	code  string
	shift bool
}

func editingCommands(kd scene.KeyChord) []string {
	if runtime.GOOS != "darwin" {
		return nil
	}
	if cmd := macEditingCommand(kd); cmd != "" {
		return []string{cmd}
	}
	return nil
}

// macEditingCommand returns the editing command of a Cmd or Cmd+Shift chord, or "".
func macEditingCommand(kd scene.KeyChord) string {
	const meta, shift = 4, 8
	if kd.Modifiers&^shift != meta {
		return ""
	}
	return macEditingCommands[macChord{kd.Code, kd.Modifiers&shift != 0}]
}

func (s *Session) runSelect(ctx context.Context, sel scene.SelectAction) error {
	el, err := s.pointAt(ctx, sel.In, inputChecks)
	if err != nil {
		return err
	}
	defer s.Release(el)

	callCtx, cancel := s.bindContext(ctx)
	defer cancel()

	retByVal := true
	res, err := call(callCtx, cdpruntime.CallFunctionOn, cdpruntime.CallFunctionOnParams{
		ObjectID: el.ObjectID,
		FunctionDeclaration: `function(wantValue, wantLabel) {
			if (this.tagName !== 'SELECT') return { ok: false, err: 'element is not a <select>' };
			const opts = Array.from(this.options);
			const match = opts.find(o => wantValue ? o.value === wantValue : o.text.trim() === wantLabel.trim());
			if (!match) return { ok: false, err: 'no matching option found' };
			this.value = match.value;
			this.dispatchEvent(new Event('input', { bubbles: true }));
			this.dispatchEvent(new Event('change', { bubbles: true }));
			return { ok: true };
		}`,
		Arguments: []*cdpruntime.CallArgument{
			{Value: mustJSON(sel.Value)},
			{Value: mustJSON(sel.Label)},
		},
		ReturnByValue: &retByVal,
	})
	if err != nil {
		return fmt.Errorf("select in %s: %w", formatLocator(sel.In), err)
	}
	if res.ExceptionDetails != nil {
		return fmt.Errorf("select in %s: %s", formatLocator(sel.In), res.ExceptionDetails.Text)
	}
	var out struct {
		OK  bool   `json:"ok"`
		Err string `json:"err"`
	}
	if err := json.Unmarshal(res.Result.Value, &out); err != nil {
		return err
	}
	if !out.OK {
		return fmt.Errorf("select in %s: %s", formatLocator(sel.In), out.Err)
	}
	return sleepCtx(ctx, 180*time.Millisecond)
}

func (s *Session) runScroll(ctx context.Context, sc scene.ScrollAction) error {
	callCtx, cancel := s.bindContext(ctx)
	defer cancel()
	await := true
	if sc.Target != nil {
		el, err := s.waitActionable(ctx, *sc.Target, actionChecks{})
		if err != nil {
			return err
		}
		defer s.Release(el)
		res, err := callWithin(callCtx, longCDPTimeout, cdpruntime.CallFunctionOn, cdpruntime.CallFunctionOnParams{
			ObjectID:            el.ObjectID,
			FunctionDeclaration: smoothScrollJS,
			AwaitPromise:        &await,
			Arguments: []*cdpruntime.CallArgument{
				{Value: mustJSON(sc.X)},
				{Value: mustJSON(sc.Y)},
			},
		})
		if err != nil {
			return fmt.Errorf("scroll target %s: %w", formatLocator(*sc.Target), err)
		}
		if res.ExceptionDetails != nil {
			return fmt.Errorf("scroll target %s: %s", formatLocator(*sc.Target), res.ExceptionDetails.Text)
		}
		return nil
	}

	res, err := callWithin(callCtx, longCDPTimeout, cdpruntime.Evaluate, cdpruntime.EvaluateParams{
		Expression:   fmt.Sprintf(`(%s).call(null, %d, %d)`, smoothScrollJS, sc.X, sc.Y),
		AwaitPromise: &await,
	})
	if err != nil {
		return fmt.Errorf("scroll window: %w", err)
	}
	if res.ExceptionDetails != nil {
		return fmt.Errorf("scroll window: %s", res.ExceptionDetails.Text)
	}
	return nil
}

// smoothScrollJS scrolls the window (this is not an element) by dx, dy, or the element
// this by dx, dy, or into the center of the view when both are 0. It finds the final
// positions of the element, its ancestors and the window with an instant scroll, then
// animates them there itself and resolves when the animation ends, so the next action
// sees the final layout on a machine of any speed. The native smooth scroll gives no
// reliable end: on a slow machine it can start, pause or end after any fixed wait.
const smoothScrollJS = `function(dx, dy) {
	const el = this instanceof Element ? this : null;
	const scrollers = new Set([document.scrollingElement]);
	for (let n = el; n; n = n.parentElement) scrollers.add(n);
	const list = [...scrollers];
	const pos = () => list.map((s) => [s.scrollLeft, s.scrollTop]);
	const from = pos();
	if (!el) {
		window.scrollBy({ left: dx, top: dy, behavior: 'instant' });
	} else if (dx === 0 && dy === 0) {
		el.scrollIntoView({ block: 'center', inline: 'center', behavior: 'instant' });
	} else {
		el.scrollBy({ left: dx, top: dy, behavior: 'instant' });
	}
	const to = pos();
	if (to.every((p, i) => p[0] === from[i][0] && p[1] === from[i][1])) return;
	const place = (k) => list.forEach((s, i) => s.scrollTo({
		left: from[i][0] + (to[i][0] - from[i][0]) * k,
		top: from[i][1] + (to[i][1] - from[i][1]) * k,
		behavior: 'instant',
	}));
	place(0);
	return new Promise((resolve) => {
		const start = performance.now();
		const frame = (now) => {
			const t = Math.min(1, Math.max(0, (now - start) / 600));
			place(t < 0.5 ? 4 * t * t * t : 1 - Math.pow(-2 * t + 2, 3) / 2);
			if (t < 1) {
				requestAnimationFrame(frame);
			} else {
				resolve();
			}
		};
		requestAnimationFrame(frame);
	});
}`

func (s *Session) runUpload(ctx context.Context, up scene.UploadAction) error {
	absFiles := make([]string, len(up.Files))
	for i, f := range up.Files {
		abs, err := filepath.Abs(f)
		if err != nil {
			return fmt.Errorf("upload file %q: %w", f, err)
		}
		if _, err := os.Stat(abs); err != nil {
			return fmt.Errorf("upload file %q not accessible: %w", f, err)
		}
		absFiles[i] = abs
	}

	el, err := s.waitActionable(ctx, up.Into, actionChecks{attached: true})
	if err != nil {
		return fmt.Errorf("upload.into: %w", err)
	}
	defer s.Release(el)

	callCtx, cancel := s.bindContext(ctx)
	defer cancel()
	if _, err := call(callCtx, dom.SetFileInputFiles, dom.SetFileInputFilesParams{
		ObjectID: el.ObjectID,
		Files:    absFiles,
	}); err != nil {
		return fmt.Errorf("set file input files on %s: %w", formatLocator(up.Into), err)
	}
	return sleepCtx(ctx, 180*time.Millisecond)
}

func (s *Session) runWait(ctx context.Context, w scene.WaitAction) error {
	since := s.prevActionStart
	timeout := 10 * time.Second
	if w.Timeout != nil {
		timeout = w.Timeout.Duration
	}
	deadline := time.Now().Add(timeout)
	var lastErr error
	for {
		err := s.checkWait(ctx, w, since, deadline)
		if err == nil {
			return nil
		}
		lastErr = err
		if time.Now().After(deadline) {
			return fmt.Errorf("wait timed out after %s: %w", timeout, lastErr)
		}
		if err := sleepCtx(ctx, 100*time.Millisecond); err != nil {
			return err
		}
	}
}

func (s *Session) runExpect(ctx context.Context, e scene.ExpectAction) error {
	if err := s.checkCondition(ctx, e.Locator, e.URL, e.Hidden, e.Value); err != nil {
		return fmt.Errorf("expect failed: %w", err)
	}
	return nil
}

func (s *Session) checkCondition(ctx context.Context, loc scene.Locator, wantURL string, hidden bool, wantValue *string) error {
	if wantURL != "" {
		callCtx, cancel := s.bindContext(ctx)
		cur, err := run(callCtx, cdpTimeout, "Runtime.evaluate", chromedp.Evaluate[string](`window.location.href`))
		cancel()
		if err != nil {
			return fmt.Errorf("read current URL: %w", err)
		}
		if !urlMatches(cur, wantURL) {
			return fmt.Errorf("URL %q does not match %q", cur, wantURL)
		}
	}
	if !loc.HasAnchor() {
		return nil
	}
	if hidden {
		n, err := s.ResolveAllCount(ctx, loc)
		if err != nil {
			return err
		}
		if n != 0 {
			return fmt.Errorf("expected %s to be hidden, but %d visible element(s) remain", formatLocator(loc), n)
		}
		return nil
	}

	el, err := s.Resolve(ctx, loc)
	if err != nil {
		return err
	}
	defer s.Release(el)

	if wantValue != nil {
		callCtx, cancel := s.bindContext(ctx)
		defer cancel()
		retByVal := true
		res, err := call(callCtx, cdpruntime.CallFunctionOn, cdpruntime.CallFunctionOnParams{
			ObjectID: el.ObjectID,
			FunctionDeclaration: `function() {
				if ('value' in this && (this.tagName === 'INPUT' || this.tagName === 'TEXTAREA' || this.tagName === 'SELECT')) {
					return String(this.value);
				}
				return (this.innerText || this.textContent || '').replace(/\s+/g, ' ').trim();
			}`,
			ReturnByValue: &retByVal,
		})
		if err != nil {
			return fmt.Errorf("read value of %s: %w", formatLocator(loc), err)
		}
		if res.ExceptionDetails != nil {
			return fmt.Errorf("read value of %s: %s", formatLocator(loc), res.ExceptionDetails.Text)
		}
		var got string
		if err := json.Unmarshal(res.Result.Value, &got); err != nil {
			return err
		}
		if got != *wantValue {
			return fmt.Errorf("%s value = %q, want %q", formatLocator(loc), got, *wantValue)
		}
	}
	return nil
}

func urlMatches(current, want string) bool {
	if current == want || strings.Contains(current, want) {
		return true
	}
	u, err := url.Parse(current)
	if err != nil {
		return false
	}
	return u.Path == want || u.RequestURI() == want
}

func (s *Session) runJS(ctx context.Context, expr string) error {
	callCtx, cancel := s.bindContext(ctx)
	defer cancel()
	await := true
	res, err := callWithin(callCtx, longCDPTimeout, cdpruntime.Evaluate, cdpruntime.EvaluateParams{
		Expression:   expr,
		AwaitPromise: &await,
	})
	if err != nil {
		return fmt.Errorf("js evaluation failed: %w", err)
	}
	if res.ExceptionDetails != nil {
		return fmt.Errorf("js exception: %s", exceptionText(res.ExceptionDetails))
	}
	return nil
}

func sleepCtx(ctx context.Context, d time.Duration) error {
	if d <= 0 {
		return nil
	}
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-t.C:
		return nil
	}
}

// checkWait checks the condition of w once. A response condition counts the responses that
// arrived after since. A js condition gets at most until deadline, because its promise can
// stay pending.
func (s *Session) checkWait(ctx context.Context, w scene.WaitAction, since, deadline time.Time) error {
	switch {
	case w.JS != "":
		return s.checkJS(ctx, w.JS, min(cdpTimeout, max(time.Until(deadline), 50*time.Millisecond)))
	case w.Response != "":
		if s.watch.sawResponse(w.Response, w.Status, since) {
			return nil
		}
		if w.Status != 0 {
			return fmt.Errorf("no %d response for %q", w.Status, w.Response)
		}
		return fmt.Errorf("no response for %q", w.Response)
	default:
		return s.checkCondition(ctx, w.Locator, w.URL, w.Hidden, nil)
	}
}

// checkJS evaluates expr in the top document within limit and returns an error unless its
// value, awaited when it is a promise, is truthy.
func (s *Session) checkJS(ctx context.Context, expr string, limit time.Duration) error {
	callCtx, cancel := s.bindContext(ctx)
	defer cancel()
	await := true
	res, err := callWithin(callCtx, limit, cdpruntime.Evaluate, cdpruntime.EvaluateParams{
		// The line break ends a trailing // comment of expr.
		Expression:    "(async () => !!(await (" + expr + "\n)))()",
		AwaitPromise:  &await,
		ReturnByValue: &await,
	})
	if err != nil {
		return fmt.Errorf("evaluate js %q: %w", expr, err)
	}
	if res.ExceptionDetails != nil {
		return fmt.Errorf("js %q threw: %s", expr, exceptionText(res.ExceptionDetails))
	}
	if string(res.Result.Value) != "true" {
		return fmt.Errorf("js %q is falsy", expr)
	}
	return nil
}
