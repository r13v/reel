package browser

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"time"

	cdpruntime "github.com/chromedp/cdproto/runtime"

	"github.com/r13v/reel/internal/scene"
)

// actionTimeout is how long an action waits for its element to become actionable.
const actionTimeout = 5 * time.Second

// actionChecks are the checks that an element passes before an action uses it, in
// addition to the locator matching exactly one element.
type actionChecks struct {
	// enabled: the element is not disabled and not aria-disabled.
	enabled bool
	// editable: the element is not read-only.
	editable bool
	// pointer: the target point (at, or the center) is the same in two animation frames, and the
	// element (or a descendant) receives a pointer event there.
	pointer bool
	// attached: the element must be in the document but need not be visible.
	attached bool
	// at: the point inside the element for the cursor and the pointer check; nil is the center.
	at *scene.Position
}

var inputChecks = actionChecks{enabled: true, pointer: true}

// errNotReady marks a failure that can pass later, when the page changes: the locator
// matches no element or several elements, or the element fails a check.
var errNotReady = errors.New("element is not ready")

type notReadyError struct{ error }

func (e notReadyError) Is(target error) bool { return target == errNotReady }
func (e notReadyError) Unwrap() error        { return e.error }

// waitActionable resolves loc and retries until the element passes checks or actionTimeout
// ends. Pointer checks scroll the element into view when it is outside the viewport, and to the
// center when a fixed or sticky element covers it. The caller releases the element.
func (s *Session) waitActionable(ctx context.Context, loc scene.Locator, checks actionChecks) (*Element, error) {
	deadline := time.Now().Add(actionTimeout)
	for {
		el, err := s.tryActionable(ctx, loc, checks)
		if err == nil {
			return el, nil
		}
		if !errors.Is(err, errNotReady) {
			return nil, err
		}
		if time.Now().After(deadline) {
			return nil, fmt.Errorf("waited %s: %w", actionTimeout, err)
		}
		if err := sleepCtx(ctx, 100*time.Millisecond); err != nil {
			return nil, err
		}
	}
}

func (s *Session) tryActionable(ctx context.Context, loc scene.Locator, checks actionChecks) (*Element, error) {
	el, err := s.resolve(ctx, loc, checks.attached)
	if err != nil {
		return nil, err
	}
	callCtx, cancel := s.bindContext(ctx)
	defer cancel()
	await, byValue := true, true
	res, err := call(callCtx, cdpruntime.CallFunctionOn, cdpruntime.CallFunctionOnParams{
		ObjectID:            el.ObjectID,
		FunctionDeclaration: jsCheckActionable,
		Arguments: []*cdpruntime.CallArgument{
			{Value: mustJSON(checks.enabled)}, {Value: mustJSON(checks.editable)}, {Value: mustJSON(checks.pointer)}, {Value: mustJSON(checks.at)},
		},
		AwaitPromise:  &await,
		ReturnByValue: &byValue,
	})
	if err == nil && res.ExceptionDetails != nil {
		err = errors.New(res.ExceptionDetails.Text)
	}
	var out struct {
		Reason string `json:"reason"`
		Rect   Rect   `json:"rect"`
		Point  Point  `json:"point"`
	}
	if err == nil {
		err = json.Unmarshal(res.Result.Value, &out)
	}
	if err != nil {
		s.Release(el)
		return nil, fmt.Errorf("check %s: %w", formatLocator(loc), err)
	}
	if out.Reason != "" {
		s.Release(el)
		return nil, notReadyError{fmt.Errorf("%s %s", formatLocator(loc), out.Reason)}
	}
	el.Rect = out.Rect
	el.Point = out.Point
	return el, nil
}

// pointAt waits until loc is actionable and moves the cursor onto its element, at checks.at
// or the center. Layout can shift, and the page can replace the element, while the cursor
// moves. So pointAt locates the element again after the move and follows it to the new point.
// The caller releases the element.
func (s *Session) pointAt(ctx context.Context, loc scene.Locator, checks actionChecks) (*Element, error) {
	el, err := s.waitActionable(ctx, loc, checks)
	if err != nil {
		return nil, err
	}
	p := el.Point
	s.Release(el)
	if err := s.MoveTo(ctx, p.X, p.Y, 0); err != nil {
		return nil, err
	}
	el, err = s.waitActionable(ctx, loc, checks)
	if err != nil {
		return nil, err
	}
	if math.Hypot(el.Point.X-p.X, el.Point.Y-p.Y) >= 1 {
		if err := s.MoveTo(ctx, el.Point.X, el.Point.Y, 120*time.Millisecond); err != nil {
			s.Release(el)
			return nil, err
		}
	}
	return el, nil
}

// jsCheckActionable returns {reason} for the first failed check, or {rect, point} when the
// element passes them all. The point is at pos, a scene.Position, or at the center. For an
// element in a frame, the hit test runs at each frame level.
const jsCheckActionable = `async function(wantEnabled, wantEditable, wantPointer, pos) {` + jsViewRect + `
	if (wantEnabled && (this.matches(':disabled') || this.getAttribute('aria-disabled') === 'true')) {
		return { reason: 'is disabled' };
	}
	if (wantEditable && (this.readOnly || this.getAttribute('aria-readonly') === 'true')) {
		return { reason: 'is read-only' };
	}
	const offset = () => {
		const b = this.getBoundingClientRect();
		if (!pos) return { x: b.width / 2, y: b.height / 2 };
		return pos.RX != null ? { x: pos.RX * b.width, y: pos.RY * b.height } : { x: pos.X, y: pos.Y };
	};
	const result = () => {
		const o = offset(), r = viewRect(this);
		return { rect: r, point: { x: r.x + o.x, y: r.y + o.y } };
	};
	if (!wantPointer) return result();
` + jsScrollIntoViewIfOutside + `
	const point = () => {
		const b = this.getBoundingClientRect(), o = offset();
		return { x: b.x + o.x, y: b.y + o.y, out: o.x >= b.width || o.y >= b.height };
	};
	const before = point();
	const frame = () => new Promise((resolve) => requestAnimationFrame(resolve));
	await frame();
	await frame();
	const now = point();
	if (now.out) return { reason: 'position is outside the element' };
	// Only the point the cursor targets must stay, so an animation that keeps it in place, such
	// as a pulse around the center, does not make the element unstable.
	if (Math.abs(now.x - before.x) >= 1 || Math.abs(now.y - before.y) >= 1) {
		return { reason: 'is not stable (the target point moves)' };
	}
	const name = (el) => {
		const bits = [el.tagName.toLowerCase()];
		if (el.id) bits.push('#' + el.id);
		if (typeof el.className === 'string' && el.className.trim()) bits.push('.' + el.className.trim().split(/\s+/).join('.'));
		return '<' + bits.join('') + '>';
	};
	// Check the point at this element's level, then at the level of each frame around it, where
	// the frame itself must be on top.
	let target = this, x = now.x, y = now.y;
	for (;;) {
		const root = target.getRootNode();
		const at = root.elementFromPoint ? root : target.ownerDocument, hit = at.elementFromPoint(x, y);
		if (!hit) return { reason: pos ? 'position is outside the viewport; scroll the page first' : 'is outside the viewport' };
		const label = hit.closest('label');
		if (hit !== target && !target.contains(hit) && !(label && label.control === target)) {
			// A sticky header or a fixed bar stays in place when the page scrolls, so center
			// the element for the next check. Do not scroll when the element moves with the
			// bar, or when the bar covers the center too, such as a modal backdrop.
			const pinned = (el) => {
				for (let n = el; n; n = n.parentElement) {
					const p = n.ownerDocument.defaultView.getComputedStyle(n).position;
					if (p === 'fixed' || p === 'sticky') return n;
				}
				return null;
			};
			const bar = pinned(hit), win = target.ownerDocument.defaultView;
			if (bar && !pinned(target) && !bar.contains(at.elementFromPoint(win.innerWidth / 2, win.innerHeight / 2))) {
				this.scrollIntoView({ block: 'center', inline: 'center', behavior: 'instant' });
			}
			return { reason: 'is covered by ' + name(hit) };
		}
		const f = target.ownerDocument.defaultView.frameElement;
		if (!f) break;
		const o = frameOffset(f);
		x += o.x;
		y += o.y;
		target = f;
	}
	return result();
}`
