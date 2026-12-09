package browser

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"
	"unicode"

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

// RunAction executes a single scene.Action in the active session.
func (s *Session) RunAction(ctx context.Context, a scene.Action, hooks ActionHooks) error {
	switch {
	case a.Goto != "":
		return s.Navigate(ctx, a.Goto)
	case a.Back != nil:
		return s.goBack(ctx)
	case a.Reload != nil:
		return s.reload(ctx)
	case a.Wait != nil:
		return s.runWait(ctx, *a.Wait)
	case a.Pause != nil:
		return sleepCtx(ctx, a.Pause.Duration)
	case a.Expect != nil:
		return s.runExpect(ctx, *a.Expect)
	case len(a.Skip) > 0:
		return s.runSkip(ctx, a.Skip, hooks)
	case a.JS != "":
		return s.runJS(a.JS)
	default:
		return s.runInputAction(ctx, a)
	}
}

func (s *Session) runInputAction(ctx context.Context, a scene.Action) error {
	switch {
	case a.Click != nil:
		return s.clickLocator(ctx, *a.Click, 1)
	case a.DblClick != nil:
		return s.clickLocator(ctx, *a.DblClick, 2)
	case a.Hover != nil:
		return s.hoverLocator(ctx, *a.Hover)
	case a.Move != nil:
		return s.runMove(ctx, *a.Move)
	case a.Type != nil:
		return s.runType(ctx, *a.Type)
	case a.Key != "":
		return s.PressKey(ctx, a.Key)
	case a.Select != nil:
		return s.runSelect(ctx, *a.Select)
	case a.Drag != nil:
		return s.runDrag(ctx, *a.Drag)
	case a.Scroll != nil:
		return s.runScroll(ctx, *a.Scroll)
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
	hist, err := chromedp.Call(callCtx, page.GetNavigationHistory, cdp.Empty{})
	if err != nil {
		return fmt.Errorf("get navigation history: %w", err)
	}
	if hist.CurrentIndex <= 0 {
		return fmt.Errorf("cannot go back: no previous history entry")
	}
	entry := hist.Entries[hist.CurrentIndex-1]
	if _, err := chromedp.Call(callCtx, page.NavigateToHistoryEntry, page.NavigateToHistoryEntryParams{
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
	if _, err := chromedp.Call(callCtx, page.Reload, page.ReloadParams{}); err != nil {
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

// MoveTo smoothly moves the mouse cursor from its current position to (tx, ty).
func (s *Session) MoveTo(ctx context.Context, tx, ty float64, dur time.Duration) error {
	callCtx, cancel := s.bindContext(ctx)
	defer cancel()
	fx, fy := s.x, s.y
	dist := math.Hypot(tx-fx, ty-fy)
	if dur <= 0 {
		ms := min(max(dist*0.75, 220), 700)
		dur = time.Duration(ms) * time.Millisecond
	}
	steps := int(dur / (16 * time.Millisecond))
	if steps < 4 {
		steps = 4
	}
	for i := 1; i <= steps; i++ {
		u := float64(i) / float64(steps)
		e := 0.5 - math.Cos(u*math.Pi)/2 // cosine ease in-out
		s.x = fx + (tx-fx)*e
		s.y = fy + (ty-fy)*e
		if _, err := chromedp.Call(callCtx, input.DispatchMouseEvent, input.DispatchMouseEventParams{
			Type: input.DispatchMouseEventTypeMouseMoved,
			X:    s.x,
			Y:    s.y,
		}); err != nil {
			return fmt.Errorf("dispatch mouse move: %w", err)
		}
		if err := sleepCtx(ctx, 16*time.Millisecond); err != nil {
			return err
		}
	}
	return nil
}

func (s *Session) clickLocator(ctx context.Context, loc scene.Locator, clicks int) error {
	el, err := s.Resolve(ctx, loc)
	if err != nil {
		return err
	}
	defer s.Release(el)

	rect, err := s.RefreshRect(el)
	if err != nil {
		return err
	}
	cx, cy := rect.Center()
	if err := s.MoveTo(ctx, cx, cy, 0); err != nil {
		return err
	}
	if err := sleepCtx(ctx, 120*time.Millisecond); err != nil {
		return err
	}
	callCtx, cancel := s.bindContext(ctx)
	defer cancel()
	for c := 1; c <= clicks; c++ {
		for _, typ := range []input.DispatchMouseEventType{
			input.DispatchMouseEventTypeMousePressed,
			input.DispatchMouseEventTypeMouseReleased,
		} {
			buttons := int64(1)
			if typ == input.DispatchMouseEventTypeMouseReleased {
				buttons = 0
			}
			if _, err := chromedp.Call(callCtx, input.DispatchMouseEvent, input.DispatchMouseEventParams{
				Type:       typ,
				X:          s.x,
				Y:          s.y,
				Button:     input.MouseButtonLeft,
				Buttons:    buttons,
				ClickCount: int64(c),
			}); err != nil {
				return fmt.Errorf("dispatch click on %s: %w", formatLocator(loc), err)
			}
			if err := sleepCtx(ctx, 60*time.Millisecond); err != nil {
				return err
			}
		}
	}
	return sleepCtx(ctx, 180*time.Millisecond)
}

func (s *Session) hoverLocator(ctx context.Context, loc scene.Locator) error {
	el, err := s.Resolve(ctx, loc)
	if err != nil {
		return err
	}
	defer s.Release(el)

	rect, err := s.RefreshRect(el)
	if err != nil {
		return err
	}
	cx, cy := rect.Center()
	return s.MoveTo(ctx, cx, cy, 0)
}

func (s *Session) runMove(ctx context.Context, m scene.MoveAction) error {
	if m.To != nil {
		return s.hoverLocator(ctx, *m.To)
	}
	return s.MoveTo(ctx, *m.X, *m.Y, 0)
}

func (s *Session) runType(ctx context.Context, t scene.TypeAction) error {
	if err := s.clickLocator(ctx, t.Into, 1); err != nil {
		return err
	}
	callCtx, cancel := s.bindContext(ctx)
	defer cancel()
	if t.Clear {
		el, err := s.Resolve(ctx, t.Into)
		if err != nil {
			return err
		}
		res, callErr := chromedp.Call(callCtx, cdpruntime.CallFunctionOn, cdpruntime.CallFunctionOnParams{
			ObjectID: el.ObjectID,
			FunctionDeclaration: `function() {
				this.focus();
				if ('value' in this) {
					this.value = '';
					this.dispatchEvent(new Event('input', { bubbles: true }));
				}
			}`,
		})
		s.Release(el)
		if callErr != nil {
			return fmt.Errorf("clear input %s: %w", formatLocator(t.Into), callErr)
		}
		if res.ExceptionDetails != nil {
			return fmt.Errorf("clear input %s: %s", formatLocator(t.Into), res.ExceptionDetails.Text)
		}
	}

	delay := 55 * time.Millisecond
	if t.Delay != nil {
		delay = t.Delay.Duration
	}
	for _, r := range t.Text {
		if _, err := chromedp.Call(callCtx, input.InsertText, input.InsertTextParams{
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

type keyDef struct {
	key        string
	code       string
	vk         int64
	text       string
	modifiers  int64
	hudDisplay string
}

// PressKey dispatches a key or chord via CDP and triggers the on-screen key HUD.
func (s *Session) PressKey(ctx context.Context, spec string) error {
	kd, err := parseKeySpec(spec)
	if err != nil {
		return err
	}

	callCtx, cancel := s.bindContext(ctx)
	defer cancel()

	// Show keystroke HUD on screen before dispatching so it's captured in video.
	_, _ = chromedp.Call(callCtx, cdpruntime.Evaluate, cdpruntime.EvaluateParams{
		Expression: fmt.Sprintf(`window.__demoShowKey && window.__demoShowKey(%q)`, kd.hudDisplay),
	})
	if err := sleepCtx(ctx, 60*time.Millisecond); err != nil {
		return err
	}

	downType := input.DispatchKeyEventTypeRawKeyDown
	if kd.text != "" && kd.modifiers == 0 {
		downType = input.DispatchKeyEventTypeKeyDown
	}
	down := input.DispatchKeyEventParams{
		Type:                  downType,
		Modifiers:             kd.modifiers,
		Key:                   kd.key,
		Code:                  kd.code,
		WindowsVirtualKeyCode: kd.vk,
		NativeVirtualKeyCode:  kd.vk,
		Text:                  kd.text,
		UnmodifiedText:        kd.text,
	}
	if _, err := chromedp.Call(callCtx, input.DispatchKeyEvent, down); err != nil {
		return fmt.Errorf("keyDown %q: %w", spec, err)
	}
	up := input.DispatchKeyEventParams{
		Type:                  input.DispatchKeyEventTypeKeyUp,
		Modifiers:             kd.modifiers,
		Key:                   kd.key,
		Code:                  kd.code,
		WindowsVirtualKeyCode: kd.vk,
		NativeVirtualKeyCode:  kd.vk,
	}
	if _, err := chromedp.Call(callCtx, input.DispatchKeyEvent, up); err != nil {
		return fmt.Errorf("keyUp %q: %w", spec, err)
	}
	return sleepCtx(ctx, 220*time.Millisecond)
}

var keyModifiers = map[string]struct {
	bit int64
	hud string
}{
	"alt":     {1, "⌥"},
	"option":  {1, "⌥"},
	"opt":     {1, "⌥"},
	"ctrl":    {2, "⌃"},
	"control": {2, "⌃"},
	"cmd":     {4, "⌘"},
	"command": {4, "⌘"},
	"meta":    {4, "⌘"},
	"shift":   {8, "⇧"},
}

var namedKeys = map[string]keyDef{
	"enter":      {key: "Enter", code: "Enter", vk: 13, text: "\r", hudDisplay: "↵ Enter"},
	"return":     {key: "Enter", code: "Enter", vk: 13, text: "\r", hudDisplay: "↵ Enter"},
	"escape":     {key: "Escape", code: "Escape", vk: 27, hudDisplay: "Esc"},
	"esc":        {key: "Escape", code: "Escape", vk: 27, hudDisplay: "Esc"},
	"tab":        {key: "Tab", code: "Tab", vk: 9, hudDisplay: "⇥ Tab"},
	"backspace":  {key: "Backspace", code: "Backspace", vk: 8, hudDisplay: "⌫"},
	"delete":     {key: "Delete", code: "Delete", vk: 46, hudDisplay: "⌦"},
	"space":      {key: " ", code: "Space", vk: 32, text: " ", hudDisplay: "Space"},
	" ":          {key: " ", code: "Space", vk: 32, text: " ", hudDisplay: "Space"},
	"arrowup":    {key: "ArrowUp", code: "ArrowUp", vk: 38, hudDisplay: "↑"},
	"up":         {key: "ArrowUp", code: "ArrowUp", vk: 38, hudDisplay: "↑"},
	"arrowdown":  {key: "ArrowDown", code: "ArrowDown", vk: 40, hudDisplay: "↓"},
	"down":       {key: "ArrowDown", code: "ArrowDown", vk: 40, hudDisplay: "↓"},
	"arrowleft":  {key: "ArrowLeft", code: "ArrowLeft", vk: 37, hudDisplay: "←"},
	"left":       {key: "ArrowLeft", code: "ArrowLeft", vk: 37, hudDisplay: "←"},
	"arrowright": {key: "ArrowRight", code: "ArrowRight", vk: 39, hudDisplay: "→"},
	"right":      {key: "ArrowRight", code: "ArrowRight", vk: 39, hudDisplay: "→"},
	"home":       {key: "Home", code: "Home", vk: 36, hudDisplay: "Home"},
	"end":        {key: "End", code: "End", vk: 35, hudDisplay: "End"},
	"pageup":     {key: "PageUp", code: "PageUp", vk: 33, hudDisplay: "PgUp"},
	"pagedown":   {key: "PageDown", code: "PageDown", vk: 34, hudDisplay: "PgDn"},
}

func parseKeySpec(spec string) (keyDef, error) {
	parts := strings.Split(spec, "+")
	var mods int64
	var hudParts []string
	var mainPart string

	for i, raw := range parts {
		p := strings.TrimSpace(raw)
		if p == "" {
			return keyDef{}, fmt.Errorf("invalid key spec %q", spec)
		}
		if i < len(parts)-1 {
			m, ok := keyModifiers[strings.ToLower(p)]
			if !ok {
				return keyDef{}, fmt.Errorf("unknown key modifier %q in %q", p, spec)
			}
			mods |= m.bit
			hudParts = append(hudParts, m.hud)
		} else {
			mainPart = p
		}
	}

	if named, ok := namedKeys[strings.ToLower(mainPart)]; ok {
		named.modifiers = mods
		hudParts = append(hudParts, named.hudDisplay)
		named.hudDisplay = strings.Join(hudParts, " ")
		return named, nil
	}

	runes := []rune(mainPart)
	if len(runes) != 1 {
		return keyDef{}, fmt.Errorf("unsupported key %q in %q", mainPart, spec)
	}
	kd := singleRuneKeyDef(runes[0], mods)
	hudParts = append(hudParts, kd.hudDisplay)
	kd.hudDisplay = strings.Join(hudParts, " ")
	return kd, nil
}

func singleRuneKeyDef(r rune, mods int64) keyDef {
	kd := keyDef{modifiers: mods}
	switch {
	case unicode.IsLetter(r):
		upper := unicode.ToUpper(r)
		keyRune := r
		if mods != 0 && (mods&8) == 0 {
			keyRune = unicode.ToLower(r)
		}
		kd.key = string(keyRune)
		kd.text = string(keyRune)
		kd.code = "Key" + string(upper)
		kd.vk = int64(upper)
		kd.hudDisplay = string(upper)
	case unicode.IsDigit(r):
		kd.key = string(r)
		kd.text = string(r)
		kd.code = "Digit" + string(r)
		kd.vk = int64(r)
		kd.hudDisplay = string(r)
	default:
		kd.key = string(r)
		kd.text = string(r)
		kd.vk = int64(r)
		kd.hudDisplay = string(r)
	}
	return kd
}

func (s *Session) runSelect(ctx context.Context, sel scene.SelectAction) error {
	el, err := s.Resolve(ctx, sel.In)
	if err != nil {
		return err
	}
	defer s.Release(el)

	rect, err := s.RefreshRect(el)
	if err != nil {
		return err
	}
	cx, cy := rect.Center()
	if err := s.MoveTo(ctx, cx, cy, 0); err != nil {
		return err
	}

	callCtx, cancel := s.bindContext(ctx)
	defer cancel()

	retByVal := true
	res, err := chromedp.Call(callCtx, cdpruntime.CallFunctionOn, cdpruntime.CallFunctionOnParams{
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

func (s *Session) runDrag(ctx context.Context, d scene.DragAction) error {
	fromEl, err := s.Resolve(ctx, d.From)
	if err != nil {
		return fmt.Errorf("drag.from: %w", err)
	}
	defer s.Release(fromEl)

	if _, err := s.RefreshRect(fromEl); err != nil {
		return err
	}

	toEl, err := s.Resolve(ctx, d.To)
	if err != nil {
		return fmt.Errorf("drag.to: %w", err)
	}
	defer s.Release(toEl)

	toRect, err := s.RefreshRect(toEl)
	if err != nil {
		return err
	}
	// Re-read fromEl's viewport coordinates in case scrolling toEl shifted the viewport.
	fromRect, err := s.CurrentRect(fromEl)
	if err != nil {
		return err
	}

	fx, fy := fromRect.Center()
	tx, ty := toRect.Center()
	if err := s.MoveTo(ctx, fx, fy, 0); err != nil {
		return err
	}
	callCtx, cancel := s.bindContext(ctx)
	defer cancel()
	if _, err := chromedp.Call(callCtx, input.DispatchMouseEvent, input.DispatchMouseEventParams{
		Type:       input.DispatchMouseEventTypeMousePressed,
		X:          s.x,
		Y:          s.y,
		Button:     input.MouseButtonLeft,
		Buttons:    1,
		ClickCount: 1,
	}); err != nil {
		return fmt.Errorf("drag mouseDown: %w", err)
	}
	if err := sleepCtx(ctx, 100*time.Millisecond); err != nil {
		return err
	}

	steps := 25
	for i := 1; i <= steps; i++ {
		u := float64(i) / float64(steps)
		e := 0.5 - math.Cos(u*math.Pi)/2
		s.x = fx + (tx-fx)*e
		s.y = fy + (ty-fy)*e
		if _, err := chromedp.Call(callCtx, input.DispatchMouseEvent, input.DispatchMouseEventParams{
			Type:    input.DispatchMouseEventTypeMouseMoved,
			X:       s.x,
			Y:       s.y,
			Button:  input.MouseButtonLeft,
			Buttons: 1,
		}); err != nil {
			return fmt.Errorf("drag mouseMove: %w", err)
		}
		if err := sleepCtx(ctx, 16*time.Millisecond); err != nil {
			return err
		}
	}

	if _, err := chromedp.Call(callCtx, input.DispatchMouseEvent, input.DispatchMouseEventParams{
		Type:       input.DispatchMouseEventTypeMouseReleased,
		X:          s.x,
		Y:          s.y,
		Button:     input.MouseButtonLeft,
		Buttons:    0,
		ClickCount: 1,
	}); err != nil {
		return fmt.Errorf("drag mouseUp: %w", err)
	}
	return sleepCtx(ctx, 180*time.Millisecond)
}

func (s *Session) runScroll(ctx context.Context, sc scene.ScrollAction) error {
	callCtx, cancel := s.bindContext(ctx)
	defer cancel()
	if sc.Target != nil {
		el, err := s.Resolve(ctx, *sc.Target)
		if err != nil {
			return err
		}
		defer s.Release(el)
		res, err := chromedp.Call(callCtx, cdpruntime.CallFunctionOn, cdpruntime.CallFunctionOnParams{
			ObjectID: el.ObjectID,
			FunctionDeclaration: `function(dx, dy) {
				if (dx === 0 && dy === 0) {
					this.scrollIntoView({ block: 'center', inline: 'center', behavior: 'smooth' });
				} else {
					this.scrollBy({ left: dx, top: dy, behavior: 'smooth' });
				}
			}`,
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
		return sleepCtx(ctx, 350*time.Millisecond)
	}

	if _, err := chromedp.Call(callCtx, cdpruntime.Evaluate, cdpruntime.EvaluateParams{
		Expression: fmt.Sprintf(`window.scrollBy({ left: %d, top: %d, behavior: 'smooth' })`, sc.X, sc.Y),
	}); err != nil {
		return fmt.Errorf("scroll window: %w", err)
	}
	return sleepCtx(ctx, 350*time.Millisecond)
}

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

	el, err := s.Resolve(ctx, up.Into)
	if err != nil {
		return fmt.Errorf("upload.into: %w", err)
	}
	defer s.Release(el)

	callCtx, cancel := s.bindContext(ctx)
	defer cancel()
	if _, err := chromedp.Call(callCtx, dom.SetFileInputFiles, dom.SetFileInputFilesParams{
		ObjectID: el.ObjectID,
		Files:    absFiles,
	}); err != nil {
		return fmt.Errorf("set file input files on %s: %w", formatLocator(up.Into), err)
	}
	return sleepCtx(ctx, 180*time.Millisecond)
}

func (s *Session) runWait(ctx context.Context, w scene.WaitAction) error {
	timeout := 10 * time.Second
	if w.Timeout != nil {
		timeout = w.Timeout.Duration
	}
	deadline := time.Now().Add(timeout)
	var lastErr error
	for {
		err := s.checkCondition(ctx, w.Locator, w.URL, w.Hidden, nil)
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
		cur, err := chromedp.Run(callCtx, chromedp.Evaluate[string](`window.location.href`))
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
		res, err := chromedp.Call(callCtx, cdpruntime.CallFunctionOn, cdpruntime.CallFunctionOnParams{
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

func (s *Session) runJS(expr string) error {
	await := true
	res, err := chromedp.Call(s.ctx, cdpruntime.Evaluate, cdpruntime.EvaluateParams{
		Expression:   expr,
		AwaitPromise: &await,
	})
	if err != nil {
		return fmt.Errorf("js evaluation failed: %w", err)
	}
	if res.ExceptionDetails != nil {
		return fmt.Errorf("js exception: %s", res.ExceptionDetails.Text)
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
