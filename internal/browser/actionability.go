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
	// pointer: the center of the element is the same in two animation frames, and the
	// element (or a descendant) receives a pointer event there.
	pointer bool
	// attached: the element must be in the document but need not be visible.
	attached bool
}

var (
	pointerChecks = actionChecks{pointer: true}
	inputChecks   = actionChecks{enabled: true, pointer: true}
)

// errNotReady marks a failure that can pass later, when the page changes: the locator
// matches no element or several elements, or the element fails a check.
var errNotReady = errors.New("element is not ready")

type notReadyError struct{ error }

func (e notReadyError) Is(target error) bool { return target == errNotReady }
func (e notReadyError) Unwrap() error        { return e.error }

// waitActionable resolves loc and retries until the element passes checks or actionTimeout
// ends. Pointer checks scroll the element into view when it is outside the viewport. The caller
// releases the element.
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
		Arguments:           []*cdpruntime.CallArgument{{Value: mustJSON(checks.enabled)}, {Value: mustJSON(checks.pointer)}},
		AwaitPromise:        &await,
		ReturnByValue:       &byValue,
	})
	if err == nil && res.ExceptionDetails != nil {
		err = errors.New(res.ExceptionDetails.Text)
	}
	var out struct {
		Reason string `json:"reason"`
		Rect   Rect   `json:"rect"`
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
	return el, nil
}

// pointAt waits until loc is actionable and moves the cursor onto the center of its element.
// Layout can shift, and the page can replace the element, while the cursor moves. So pointAt
// locates the element again after the move and follows it to its new center. The caller
// releases the element.
func (s *Session) pointAt(ctx context.Context, loc scene.Locator, checks actionChecks) (*Element, error) {
	el, err := s.waitActionable(ctx, loc, checks)
	if err != nil {
		return nil, err
	}
	cx, cy := el.Rect.Center()
	s.Release(el)
	if err := s.MoveTo(ctx, cx, cy, 0); err != nil {
		return nil, err
	}
	el, err = s.waitActionable(ctx, loc, checks)
	if err != nil {
		return nil, err
	}
	if nx, ny := el.Rect.Center(); math.Hypot(nx-cx, ny-cy) >= 1 {
		if err := s.MoveTo(ctx, nx, ny, 120*time.Millisecond); err != nil {
			s.Release(el)
			return nil, err
		}
	}
	return el, nil
}

// jsCheckActionable returns {reason} for the first failed check, or {rect} when the element
// passes them all. For an element in a frame, the hit test runs at each frame level.
const jsCheckActionable = `async function(wantEnabled, wantPointer) {` + jsViewRect + `
	if (wantEnabled && (this.matches(':disabled') || this.getAttribute('aria-disabled') === 'true')) {
		return { reason: 'is disabled' };
	}
	if (!wantPointer) return { rect: viewRect(this) };
` + jsScrollIntoViewIfOutside + `
	const center = (el) => {
		const b = el.getBoundingClientRect();
		return { x: b.x + b.width / 2, y: b.y + b.height / 2 };
	};
	const before = center(this);
	const frame = () => new Promise((resolve) => requestAnimationFrame(resolve));
	await frame();
	await frame();
	const now = center(this);
	// The cursor targets the center, so an animation that keeps the center in place, such as
	// a pulse, does not make the element unstable.
	if (Math.abs(now.x - before.x) >= 1 || Math.abs(now.y - before.y) >= 1) {
		return { reason: 'is not stable (its center moves)' };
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
		const hit = (root.elementFromPoint ? root : target.ownerDocument).elementFromPoint(x, y);
		if (!hit) return { reason: 'is outside the viewport' };
		const label = hit.closest('label');
		if (hit !== target && !target.contains(hit) && !(label && label.control === target)) {
			return { reason: 'is covered by ' + name(hit) };
		}
		const f = target.ownerDocument.defaultView.frameElement;
		if (!f) break;
		const o = frameOffset(f);
		x += o.x;
		y += o.y;
		target = f;
	}
	return { rect: viewRect(this) };
}`
