package browser

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"time"

	"github.com/chromedp/cdproto/cdp"
	"github.com/chromedp/cdproto/input"
	cdpruntime "github.com/chromedp/cdproto/runtime"
	"github.com/chromedp/chromedp"

	"github.com/r13v/reel/internal/scene"
)

// mouseButtons maps a scene.ParseButton name to its CDP button and its bit in the CDP buttons
// mask.
var mouseButtons = map[string]struct {
	button input.MouseButton
	bit    int64
}{
	"left":   {input.MouseButtonLeft, 1},
	"right":  {input.MouseButtonRight, 2},
	"middle": {input.MouseButtonMiddle, 4},
}

// MoveTo smoothly moves the mouse cursor from its current position to (tx, ty). During a drag,
// the moves carry the held left button. On a touch screen, a finger that is not down jumps to
// (tx, ty), and a finger that is down moves there.
func (s *Session) MoveTo(ctx context.Context, tx, ty float64, dur time.Duration) error {
	touch := s.screen.vp.HasTouch
	if touch && !s.dragging {
		s.x, s.y = tx, ty
		return nil
	}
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
		if touch {
			if err := s.touch(callCtx, input.DispatchTouchEventTypeTouchMove); err != nil {
				return err
			}
		} else {
			p := input.DispatchMouseEventParams{Type: input.DispatchMouseEventTypeMouseMoved}
			if s.dragging {
				p.Button, p.Buttons = input.MouseButtonLeft, 1
			}
			if err := s.mouse(callCtx, p); err != nil {
				return err
			}
		}
		if err := sleepCtx(ctx, 16*time.Millisecond); err != nil {
			return err
		}
	}
	return nil
}

// touch dispatches one touch event of a finger at the cursor.
func (s *Session) touch(ctx context.Context, typ input.DispatchTouchEventType) error {
	points := []*input.TouchPoint{}
	if typ != input.DispatchTouchEventTypeTouchEnd {
		x, y := s.screen.inputPoint(s.x, s.y)
		points = append(points, &input.TouchPoint{X: x, Y: y})
	}
	if _, err := call(ctx, input.DispatchTouchEvent, input.DispatchTouchEventParams{Type: typ, TouchPoints: points}); err != nil {
		return fmt.Errorf("dispatch %s: %w", typ, err)
	}
	return nil
}

// press puts the finger down on a touch screen, or presses the left mouse button.
func (s *Session) press(ctx context.Context) error {
	if s.screen.vp.HasTouch {
		return s.touch(ctx, input.DispatchTouchEventTypeTouchStart)
	}
	return s.mouse(ctx, input.DispatchMouseEventParams{
		Type: input.DispatchMouseEventTypeMousePressed, Button: input.MouseButtonLeft, Buttons: 1, ClickCount: 1,
	})
}

// release lifts the finger, or releases the left mouse button.
func (s *Session) release(ctx context.Context) error {
	if s.screen.vp.HasTouch {
		return s.touch(ctx, input.DispatchTouchEventTypeTouchEnd)
	}
	return s.mouse(ctx, input.DispatchMouseEventParams{
		Type: input.DispatchMouseEventTypeMouseReleased, Button: input.MouseButtonLeft, ClickCount: 1,
	})
}

// mouse dispatches one mouse event at the cursor.
func (s *Session) mouse(ctx context.Context, p input.DispatchMouseEventParams) error {
	p.X, p.Y = s.screen.inputPoint(s.x, s.y)
	if _, err := call(ctx, input.DispatchMouseEvent, p); err != nil {
		return fmt.Errorf("dispatch %s: %w", p.Type, err)
	}
	return nil
}

// click clicks p clicks times. With hud set, a click with modifiers shows them on the key HUD.
func (s *Session) click(ctx context.Context, p scene.PointerAction, clicks int, hud bool) error {
	mods, label, err := scene.ParseModifiers(p.Modifiers)
	if err != nil {
		return err
	}
	button, err := scene.ParseButton(p.Button)
	if err != nil {
		return err
	}
	el, err := s.pointAt(ctx, p.Locator, actionChecks{enabled: true, pointer: true, at: p.Position})
	if err != nil {
		return err
	}
	s.Release(el)
	callCtx, cancel := s.bindContext(ctx)
	defer cancel()
	if label != "" {
		if err := s.showKeyHUD(callCtx, label+map[int]string{1: " Click", 2: " Double-click"}[clicks], hud); err != nil {
			return err
		}
	}
	if err := sleepCtx(ctx, 120*time.Millisecond); err != nil {
		return err
	}
	if s.screen.vp.HasTouch {
		return s.tap(ctx, callCtx, p.Locator, clicks)
	}
	b := mouseButtons[button]
	for c := int64(1); c <= int64(clicks); c++ {
		if c > 1 {
			if err := sleepCtx(ctx, 60*time.Millisecond); err != nil {
				return err
			}
		}
		// Release at once: a page that replaces the element between the press and the
		// release gets no click event.
		for _, ev := range []struct {
			typ     input.DispatchMouseEventType
			buttons int64
		}{{input.DispatchMouseEventTypeMousePressed, b.bit}, {input.DispatchMouseEventTypeMouseReleased, 0}} {
			if err := s.mouse(callCtx, input.DispatchMouseEventParams{
				Type: ev.typ, Button: b.button, Buttons: ev.buttons, ClickCount: c, Modifiers: mods,
			}); err != nil {
				if errors.Is(err, chromedp.ErrTargetDetached) {
					return nil // The page closed its tab in reply to the click.
				}
				return fmt.Errorf("click on %s: %w", formatLocator(p.Locator), err)
			}
		}
	}
	return sleepCtx(ctx, 180*time.Millisecond)
}

func (s *Session) hover(ctx context.Context, p scene.PointerAction) error {
	el, err := s.pointAt(ctx, p.Locator, actionChecks{pointer: true, at: p.Position})
	if err != nil {
		return err
	}
	s.Release(el)
	return nil
}

// wheelParams are the parameters of a mouseWheel event. Chrome requires deltaX and deltaY,
// and input.DispatchMouseEventParams omits a zero delta.
type wheelParams struct {
	Type   input.DispatchMouseEventType `json:"type"`
	X      float64                      `json:"x"`
	Y      float64                      `json:"y"`
	DeltaX float64                      `json:"deltaX"`
	DeltaY float64                      `json:"deltaY"`
}

var dispatchWheel = cdp.Command[wheelParams, cdp.Empty]{Method: input.CommandDispatchMouseEvent}

// runWheel turns the wheel in steps of one frame each, so zoom and pan animations look smooth
// in the recording.
func (s *Session) runWheel(ctx context.Context, w scene.WheelAction) error {
	if w.HasAnchor() {
		el, err := s.pointAt(ctx, w.Locator, actionChecks{pointer: true, at: w.Position})
		if err != nil {
			return err
		}
		s.Release(el)
	}
	callCtx, cancel := s.bindContext(ctx)
	defer cancel()
	steps := min(max(int(math.Ceil(max(math.Abs(w.DX), math.Abs(w.DY))/20)), 1), 60)
	x, y := s.screen.inputPoint(s.x, s.y)
	for range steps {
		if _, err := call(callCtx, dispatchWheel, wheelParams{
			Type: input.DispatchMouseEventTypeMouseWheel, X: x, Y: y,
			DeltaX: w.DX / float64(steps), DeltaY: w.DY / float64(steps),
		}); err != nil {
			return fmt.Errorf("dispatch mouseWheel: %w", err)
		}
		if err := sleepCtx(ctx, 16*time.Millisecond); err != nil {
			return err
		}
	}
	return sleepCtx(ctx, 200*time.Millisecond)
}

// runDrag presses the mouse on drag.from, moves to drag.to or by dx, dy, and releases. Chrome
// starts a native HTML5 drag from these events when the element is draggable.
func (s *Session) runDrag(ctx context.Context, d scene.DragAction) error {
	// Locate drag.to before the press, so a missing target fails before the drag starts.
	var tx, ty float64
	if d.To != nil {
		toEl, err := s.waitActionable(ctx, *d.To, actionChecks{})
		if err != nil {
			return fmt.Errorf("drag.to: %w", err)
		}
		s.Release(toEl)
		tx, ty = toEl.Rect.Center()
	}
	fromEl, err := s.pointAt(ctx, d.From, actionChecks{pointer: true, at: d.Position})
	if err != nil {
		return fmt.Errorf("drag.from: %w", err)
	}
	s.Release(fromEl)
	callCtx, cancel := s.bindContext(ctx)
	defer cancel()
	fx, fy := s.x, s.y
	if d.To == nil {
		tx, ty = fx+d.DX, fy+d.DY
		if err := s.checkInViewport(callCtx, tx, ty); err != nil {
			return fmt.Errorf("drag: %w", err)
		}
	}
	if err := s.press(callCtx); err != nil {
		return fmt.Errorf("drag: %w", err)
	}
	s.dragging = true
	err = s.dragTo(ctx, d, tx, ty)
	s.dragging = false
	if rerr := s.release(callCtx); rerr != nil {
		return errors.Join(err, fmt.Errorf("drag: %w", rerr))
	}
	if err != nil {
		return err
	}
	return sleepCtx(ctx, 180*time.Millisecond)
}

// dragTo moves the held cursor toward (tx, ty), the first estimate of the drop point. It starts
// the drag with a short move: Chrome starts a native drag on the first move past its threshold,
// and a scroll before that move cancels it. Then it reads drag.to again, because the start of a
// drag can shift the layout, scrolls it into view when it is outside, and moves there.
func (s *Session) dragTo(ctx context.Context, d scene.DragAction, tx, ty float64) error {
	if dist := math.Hypot(tx-s.x, ty-s.y); dist > 0 {
		step := min(6, dist) / dist
		if err := s.MoveTo(ctx, s.x+(tx-s.x)*step, s.y+(ty-s.y)*step, 50*time.Millisecond); err != nil {
			return err
		}
	}
	if d.To != nil {
		toEl, err := s.waitActionable(ctx, *d.To, actionChecks{})
		if err != nil {
			return fmt.Errorf("drag.to: %w", err)
		}
		r, err := s.RefreshRect(toEl)
		s.Release(toEl)
		if err != nil {
			return fmt.Errorf("drag.to: %w", err)
		}
		tx, ty = r.Center()
	}
	return s.MoveTo(ctx, tx, ty, 400*time.Millisecond)
}

func (s *Session) checkInViewport(ctx context.Context, x, y float64) error {
	byValue := true
	res, err := call(ctx, cdpruntime.Evaluate, cdpruntime.EvaluateParams{
		Expression: `[innerWidth, innerHeight]`, ReturnByValue: &byValue,
	})
	if err != nil {
		return fmt.Errorf("read viewport size: %w", err)
	}
	var size [2]float64
	if err := json.Unmarshal(res.Result.Value, &size); err != nil {
		return err
	}
	if x < 0 || y < 0 || x >= size[0] || y >= size[1] {
		return fmt.Errorf("end point (%.0f, %.0f) is outside the %.0fx%.0f viewport", x, y, size[0], size[1])
	}
	return nil
}

// showKeyHUD shows label on the key HUD unless show is false or the scene turned the HUD off.
func (s *Session) showKeyHUD(ctx context.Context, label string, show bool) error {
	if !show || s.hud == scene.HUDOff {
		return nil
	}
	if _, err := call(ctx, cdpruntime.Evaluate, cdpruntime.EvaluateParams{
		Expression: fmt.Sprintf(`window.__demoShowKey && window.__demoShowKey(%q)`, label),
	}); err != nil {
		return fmt.Errorf("show key HUD: %w", err)
	}
	return nil
}

// tap taps the finger at the cursor clicks times. Chrome turns a tap into a click.
func (s *Session) tap(ctx, callCtx context.Context, loc scene.Locator, taps int) error {
	for range taps {
		for _, typ := range []input.DispatchTouchEventType{input.DispatchTouchEventTypeTouchStart, input.DispatchTouchEventTypeTouchEnd} {
			if err := s.touch(callCtx, typ); err != nil {
				if errors.Is(err, chromedp.ErrTargetDetached) {
					return nil // The page closed its tab in reply to the tap.
				}
				return fmt.Errorf("tap on %s: %w", formatLocator(loc), err)
			}
			if err := sleepCtx(ctx, 60*time.Millisecond); err != nil {
				return err
			}
		}
	}
	return sleepCtx(ctx, 180*time.Millisecond)
}
