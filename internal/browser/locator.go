package browser

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"sync/atomic"

	"github.com/chromedp/cdproto/accessibility"
	"github.com/chromedp/cdproto/cdp"
	"github.com/chromedp/cdproto/dom"
	cdpruntime "github.com/chromedp/cdproto/runtime"

	"github.com/r13v/reel/internal/scene"
)

// Rect is a viewport-relative bounding rectangle in CSS pixels of the page. For an element in
// a frame, it is relative to the top-level viewport.
type Rect struct {
	X float64 `json:"x"`
	Y float64 `json:"y"`
	W float64 `json:"w"`
	H float64 `json:"h"`
}

// Point is a point in top-level viewport coordinates.
type Point struct {
	X float64 `json:"x"`
	Y float64 `json:"y"`
}

// Center returns the midpoint of the rectangle.
func (r Rect) Center() (float64, float64) {
	return r.X + r.W/2, r.Y + r.H/2
}

// Element represents a uniquely resolved visible DOM element.
type Element struct {
	ObjectID cdpruntime.RemoteObjectID
	Rect     Rect
	Point    Point // where the cursor goes; set by the actionability check
	Tag      string
	Desc     string
	group    string
}

// Release frees the remote object handles associated with this element resolution.
func (s *Session) Release(el *Element) {
	if el == nil || el.group == "" {
		return
	}
	_, _ = call(s.ctx, cdpruntime.ReleaseObjectGroup, cdpruntime.ReleaseObjectGroupParams{
		ObjectGroup: el.group,
	})
}

type candidateMeta struct {
	Rect Rect   `json:"rect"`
	Tag  string `json:"tag"`
	Desc string `json:"desc"`
}

type resolvedCandidate struct {
	objectID cdpruntime.RemoteObjectID
	meta     candidateMeta
}

var (
	locGroupSeq    atomic.Int64
	errZeroVisible = errors.New("matched 0 visible elements")
)

func nextObjectGroup() string {
	return fmt.Sprintf("reel-loc-%d", locGroupSeq.Add(1))
}

// Resolve locates exactly one visible element matching loc, or fails with candidate details.
func (s *Session) Resolve(ctx context.Context, loc scene.Locator) (*Element, error) {
	return s.resolve(ctx, loc, false)
}

// resolve locates exactly one element matching loc. With attached, the element (and the
// within container) must be in the document but need not be visible, as a styled-away
// <input type="file"> is. Otherwise it must be visible.
func (s *Session) resolve(ctx context.Context, loc scene.Locator, attached bool) (*Element, error) {
	callCtx, cancel := s.bindContext(ctx)
	defer cancel()
	group := nextObjectGroup()
	el, err := s.resolveIn(callCtx, "", loc, group, attached)
	if err != nil {
		_, _ = call(callCtx, cdpruntime.ReleaseObjectGroup, cdpruntime.ReleaseObjectGroupParams{
			ObjectGroup: group,
		})
		return nil, err
	}
	el.group = group
	return el, nil
}

// ResolveAllCount returns the number of visible elements currently matching loc (used for hidden/wait checks).
func (s *Session) ResolveAllCount(ctx context.Context, loc scene.Locator) (int, error) {
	callCtx, cancel := s.bindContext(ctx)
	defer cancel()
	group := nextObjectGroup()
	defer func() {
		_, _ = call(callCtx, cdpruntime.ReleaseObjectGroup, cdpruntime.ReleaseObjectGroupParams{
			ObjectGroup: group,
		})
	}()
	cands, err := s.candidates(callCtx, "", loc, group, false)
	if errors.Is(err, errZeroVisible) {
		return 0, nil
	}
	return len(cands), err
}

// resolveIn locates exactly one element matching loc inside base (the top document when empty).
func (s *Session) resolveIn(callCtx context.Context, base cdpruntime.RemoteObjectID, loc scene.Locator, group string, attached bool) (*Element, error) {
	cands, err := s.candidates(callCtx, base, loc, group, attached)
	if err != nil {
		return nil, err
	}
	metas := make([]candidateMeta, len(cands))
	for i, c := range cands {
		metas[i] = c.meta
	}
	idx, err := pickCandidateIndex(loc, metas, attached)
	if err != nil {
		return nil, err
	}
	chosen := cands[idx]
	return &Element{
		ObjectID: chosen.objectID,
		Rect:     chosen.meta.Rect,
		Tag:      chosen.meta.Tag,
		Desc:     chosen.meta.Desc,
	}, nil
}

// candidates returns every element inside base that matches loc, in document order.
func (s *Session) candidates(callCtx context.Context, base cdpruntime.RemoteObjectID, loc scene.Locator, group string, attached bool) ([]resolvedCandidate, error) {
	root, err := s.scopeRoot(callCtx, base, loc, group, attached)
	if err != nil {
		return nil, err
	}
	var cands []resolvedCandidate
	if loc.Role != "" {
		cands, err = s.queryByRole(callCtx, root, loc, group, attached)
	} else {
		cands, err = s.queryByDOM(callCtx, root, loc, group, attached)
	}
	if err != nil || loc.Has == nil {
		return cands, err
	}
	kept := cands[:0]
	for _, c := range cands {
		inner, err := s.candidates(callCtx, c.objectID, *loc.Has, group, false)
		if err != nil && !errors.Is(err, errZeroVisible) {
			return nil, fmt.Errorf("has: %w", err)
		}
		if len(inner) > 0 {
			kept = append(kept, c)
		}
	}
	return kept, nil
}

// scopeRoot returns the node that loc searches in: base (the top document when empty), then
// the document of the loc.Frame iframe, then the loc.Within element.
func (s *Session) scopeRoot(callCtx context.Context, base cdpruntime.RemoteObjectID, loc scene.Locator, group string, attached bool) (cdpruntime.RemoteObjectID, error) {
	root := base
	if root == "" {
		res, err := call(callCtx, cdpruntime.Evaluate, cdpruntime.EvaluateParams{
			Expression:  "document",
			ObjectGroup: group,
		})
		if err != nil {
			return "", fmt.Errorf("resolve document root: %w", err)
		}
		if res.ExceptionDetails != nil {
			return "", fmt.Errorf("resolve document root: %s", res.ExceptionDetails.Text)
		}
		root = res.Result.ObjectID
	}
	if loc.Frame != nil {
		frame, err := s.resolveIn(callCtx, root, *loc.Frame, group, false)
		if err != nil {
			return "", fmt.Errorf("frame: %w", err)
		}
		root, err = s.frameDocument(callCtx, frame, *loc.Frame, group)
		if err != nil {
			return "", err
		}
	}
	if loc.Within != nil {
		parent, err := s.resolveIn(callCtx, root, *loc.Within, group, attached)
		if err != nil {
			return "", fmt.Errorf("within: %w", err)
		}
		root = parent.ObjectID
	}
	return root, nil
}

// frameDocument returns the document of the iframe el, in the JavaScript world of the frame, so
// the elements found in it and the accessibility nodes of the frame share one world.
func (s *Session) frameDocument(callCtx context.Context, el *Element, frameLoc scene.Locator, group string) (cdpruntime.RemoteObjectID, error) {
	byValue := true
	res, err := call(callCtx, cdpruntime.CallFunctionOn, cdpruntime.CallFunctionOnParams{
		ObjectID:            el.ObjectID,
		FunctionDeclaration: jsFrameProblem,
		ReturnByValue:       &byValue,
	})
	if err == nil && res.ExceptionDetails != nil {
		err = errors.New(exceptionText(res.ExceptionDetails))
	}
	var problem string
	if err == nil {
		err = json.Unmarshal(res.Result.Value, &problem)
	}
	if err != nil {
		return "", fmt.Errorf("enter frame %s: %w", formatLocator(frameLoc), err)
	}
	if problem != "" {
		return "", fmt.Errorf("frame %s %s", formatLocator(frameLoc), problem)
	}
	node, err := call(callCtx, dom.DescribeNode, dom.DescribeNodeParams{ObjectID: el.ObjectID})
	if err != nil {
		return "", fmt.Errorf("describe frame %s: %w", formatLocator(frameLoc), err)
	}
	if node.Node.ContentDocument == nil {
		return "", fmt.Errorf("frame %s has no document yet", formatLocator(frameLoc))
	}
	doc, err := call(callCtx, dom.ResolveNode, dom.ResolveNodeParams{
		BackendNodeID: node.Node.ContentDocument.BackendNodeID,
		ObjectGroup:   group,
	})
	if err != nil {
		return "", fmt.Errorf("resolve document of frame %s: %w", formatLocator(frameLoc), err)
	}
	return doc.Object.ObjectID, nil
}

func (s *Session) queryByRole(callCtx context.Context, rootID cdpruntime.RemoteObjectID, loc scene.Locator, group string, attached bool) ([]resolvedCandidate, error) {
	params := accessibility.QueryAXTreeParams{ObjectID: rootID, Role: loc.Role}
	if !isPattern(loc.Name) {
		params.AccessibleName = loc.Name
	}
	axRes, err := call(callCtx, accessibility.QueryAXTree, params)
	if err != nil {
		return nil, fmt.Errorf("Accessibility.queryAXTree(%s): %w", formatLocator(loc), err)
	}

	seen := make(map[cdp.BackendNodeID]bool)
	var names []json.RawMessage
	var els []*cdpruntime.CallArgument
	for _, node := range axRes.Nodes {
		if node.Ignored || node.BackendDOMNodeID == 0 || seen[node.BackendDOMNodeID] {
			continue
		}
		seen[node.BackendDOMNodeID] = true
		domRes, err := call(callCtx, dom.ResolveNode, dom.ResolveNodeParams{
			BackendNodeID: node.BackendDOMNodeID,
			ObjectGroup:   group,
		})
		if err != nil || domRes.Object == nil || domRes.Object.ObjectID == "" {
			continue
		}
		name := json.RawMessage(`""`)
		if node.Name != nil && len(node.Name.Value) > 0 {
			name = node.Name.Value
		}
		names = append(names, name)
		els = append(els, &cdpruntime.CallArgument{ObjectID: domRes.Object.ObjectID})
	}
	args := append([]*cdpruntime.CallArgument{{Value: mustJSON(loc)}, {Value: mustJSON(attached)}, {Value: mustJSON(names)}}, els...)
	return s.queryCandidates(callCtx, rootID, jsFilterRoleCandidates, args, loc, group)
}

func (s *Session) queryByDOM(callCtx context.Context, rootID cdpruntime.RemoteObjectID, loc scene.Locator, group string, attached bool) ([]resolvedCandidate, error) {
	args := []*cdpruntime.CallArgument{{Value: mustJSON(loc)}, {Value: mustJSON(attached)}}
	return s.queryCandidates(callCtx, rootID, jsQueryDOMCandidates, args, loc, group)
}

// queryCandidates calls fn on the root with args. fn returns an array of the matching elements.
func (s *Session) queryCandidates(callCtx context.Context, rootID cdpruntime.RemoteObjectID, fn string, args []*cdpruntime.CallArgument, loc scene.Locator, group string) ([]resolvedCandidate, error) {
	arrRes, err := call(callCtx, cdpruntime.CallFunctionOn, cdpruntime.CallFunctionOnParams{
		ObjectID:            rootID,
		FunctionDeclaration: fn,
		Arguments:           args,
		ObjectGroup:         group,
	})
	if err == nil && arrRes.ExceptionDetails != nil {
		err = errors.New(exceptionText(arrRes.ExceptionDetails))
	}
	if err != nil {
		return nil, fmt.Errorf("query locator %s: %w", formatLocator(loc), err)
	}
	arrID := arrRes.Result.ObjectID

	retByVal := true
	metaRes, err := call(callCtx, cdpruntime.CallFunctionOn, cdpruntime.CallFunctionOnParams{
		ObjectID:            arrID,
		FunctionDeclaration: jsDescribeCandidateArray,
		ReturnByValue:       &retByVal,
	})
	if err == nil && metaRes.ExceptionDetails != nil {
		err = errors.New(exceptionText(metaRes.ExceptionDetails))
	}
	if err != nil {
		return nil, fmt.Errorf("describe locator candidates %s: %w", formatLocator(loc), err)
	}
	var metas []candidateMeta
	if err := json.Unmarshal(metaRes.Result.Value, &metas); err != nil {
		return nil, fmt.Errorf("unmarshal locator candidates: %w", err)
	}

	own := true
	props, err := call(callCtx, cdpruntime.GetProperties, cdpruntime.GetPropertiesParams{
		ObjectID:      arrID,
		OwnProperties: &own,
	})
	if err != nil {
		return nil, fmt.Errorf("list locator candidates %s: %w", formatLocator(loc), err)
	}
	out := make([]resolvedCandidate, len(metas))
	for _, p := range props.Result {
		i, err := strconv.Atoi(p.Name)
		if err != nil {
			continue // not an index, such as length
		}
		out[i] = resolvedCandidate{objectID: p.Value.ObjectID, meta: metas[i]}
	}
	return out, nil
}

// exceptionText returns the message of a page exception, such as an invalid regular expression.
func exceptionText(d *cdpruntime.ExceptionDetails) string {
	if d.Exception != nil && d.Exception.Description != "" {
		return strings.SplitN(d.Exception.Description, "\n", 2)[0]
	}
	if d.Exception != nil && d.Exception.Type == cdpruntime.RemoteObjectTypeString {
		var s string
		if json.Unmarshal(d.Exception.Value, &s) == nil {
			return s
		}
	}
	return d.Text
}

// patternRE is the /pattern/flags form of a regular expression in a locator text value. It
// must stay equal to jsPattern.
var patternRE = regexp.MustCompile(`(?s)^/(.+)/([dimsuv]*)$`)

// isPattern reports whether a locator text value is a /pattern/flags regular expression.
func isPattern(v string) bool {
	return patternRE.MatchString(v)
}

func pickCandidateIndex(loc scene.Locator, metas []candidateMeta, attached bool) (int, error) {
	kind := "visible"
	if attached {
		kind = "attached"
	}
	if loc.Nth != nil {
		idx := *loc.Nth - 1
		if idx < 0 || idx >= len(metas) {
			return -1, notReadyError{fmt.Errorf("locator %s requested nth=%d, found %d %s element(s)%s",
				formatLocator(loc), *loc.Nth, len(metas), kind, formatCandidates(metas))}
		}
		return idx, nil
	}
	if len(metas) == 0 && attached {
		return -1, notReadyError{fmt.Errorf("locator %s matched 0 attached elements", formatLocator(loc))}
	}
	if len(metas) == 0 {
		return -1, notReadyError{fmt.Errorf("locator %s %w", formatLocator(loc), errZeroVisible)}
	}
	switch {
	case loc.First:
		return 0, nil
	case loc.Last:
		return len(metas) - 1, nil
	case len(metas) > 1:
		return -1, notReadyError{fmt.Errorf("locator %s matched %d %s elements (must match exactly 1; refine locator or set nth, first, or last)%s",
			formatLocator(loc), len(metas), kind, formatCandidates(metas))}
	}
	return 0, nil
}

func formatCandidates(metas []candidateMeta) string {
	if len(metas) == 0 {
		return ""
	}
	var b strings.Builder
	b.WriteString(":")
	limit := len(metas)
	if limit > 8 {
		limit = 8
	}
	for i := 0; i < limit; i++ {
		m := metas[i]
		fmt.Fprintf(&b, "\n  [%d] <%s> %s (x=%.0f y=%.0f w=%.0f h=%.0f)",
			i+1, m.Tag, m.Desc, m.Rect.X, m.Rect.Y, m.Rect.W, m.Rect.H)
	}
	if len(metas) > limit {
		fmt.Fprintf(&b, "\n  ... and %d more", len(metas)-limit)
	}
	return b.String()
}

func formatLocator(loc scene.Locator) string {
	var parts []string
	for _, sub := range []struct {
		key string
		loc *scene.Locator
	}{{"frame", loc.Frame}, {"within", loc.Within}} {
		if sub.loc != nil {
			parts = append(parts, sub.key+"="+formatLocator(*sub.loc))
		}
	}
	for _, f := range []struct{ key, val string }{
		{"role", loc.Role},
		{"name", loc.Name},
		{"testid", loc.TestID},
		{"label", loc.Label},
		{"placeholder", loc.Placeholder},
		{"title", loc.Title},
		{"alt", loc.Alt},
		{"text", loc.Text},
		{"css", loc.CSS},
		{"xpath", loc.XPath},
		{"hasText", loc.HasText},
	} {
		if f.val != "" {
			parts = append(parts, fmt.Sprintf("%s=%q", f.key, f.val))
		}
	}
	if loc.Has != nil {
		parts = append(parts, "has="+formatLocator(*loc.Has))
	}
	switch {
	case loc.Nth != nil:
		parts = append(parts, fmt.Sprintf("nth=%d", *loc.Nth))
	case loc.First:
		parts = append(parts, "first")
	case loc.Last:
		parts = append(parts, "last")
	}
	return "{" + strings.Join(parts, ", ") + "}"
}

func mustJSON(v any) []byte {
	b, err := json.Marshal(v)
	if err != nil {
		panic(err)
	}
	return b
}

// RefreshRect scrolls el into view if outside the viewport and returns its fresh bounding rect in
// CSS pixels of the page, the coordinates of input events.
func (s *Session) RefreshRect(el *Element) (Rect, error) {
	return s.measure(el, `function() {`+jsViewRect+jsScrollIntoViewIfOutside+` return viewRect(this); }`)
}

// ScreenRect is RefreshRect in CSS pixels of the screen, the coordinates of the video overlays.
// They differ from the page when a mobile page is zoomed.
func (s *Session) ScreenRect(el *Element) (Rect, error) {
	return s.measure(el, `function() {`+jsViewRect+jsScrollIntoViewIfOutside+` return toScreen(viewRect(this)); }`)
}

func (s *Session) measure(el *Element, fn string) (Rect, error) {
	retByVal := true
	res, err := call(s.ctx, cdpruntime.CallFunctionOn, cdpruntime.CallFunctionOnParams{
		ObjectID:            el.ObjectID,
		FunctionDeclaration: fn,
		ReturnByValue:       &retByVal,
	})
	if err != nil {
		return Rect{}, fmt.Errorf("measure element rect: %w", err)
	}
	if res.ExceptionDetails != nil {
		return Rect{}, fmt.Errorf("measure element rect: %s", res.ExceptionDetails.Text)
	}
	var rect Rect
	if err := json.Unmarshal(res.Result.Value, &rect); err != nil {
		return Rect{}, err
	}
	el.Rect = rect
	return rect, nil
}

// jsViewRect defines frameOffset(f), the position of the content box of iframe f in its own
// viewport, viewRect(el), the bounding rect of el in the top-level viewport, and toScreen(r), a rect of
// the top-level viewport on the screen.
const jsViewRect = `
const frameOffset = (f) => {
	const fr = f.getBoundingClientRect();
	const st = f.ownerDocument.defaultView.getComputedStyle(f);
	return { x: fr.x + f.clientLeft + parseFloat(st.paddingLeft), y: fr.y + f.clientTop + parseFloat(st.paddingTop) };
};
const viewRect = (el) => {
	const r = el.getBoundingClientRect();
	let x = r.x, y = r.y;
	for (let win = el.ownerDocument.defaultView; win.frameElement; win = win.parent) {
		const o = frameOffset(win.frameElement);
		x += o.x;
		y += o.y;
	}
	return { x, y, w: r.width, h: r.height };
};
// toScreen converts a rect in the layout viewport to the visual viewport, which is the screen.
// They differ when a mobile page is zoomed, such as a page without <meta name="viewport">.
const toScreen = (r) => {
	const v = window.top.visualViewport;
	return { x: (r.x - v.offsetLeft) * v.scale, y: (r.y - v.offsetTop) * v.scale, w: r.w * v.scale, h: r.h * v.scale };
};
`

// jsScrollIntoViewIfOutside centers this element in the view when part of it is outside the
// viewport of its own frame or of any frame around it. It needs jsViewRect.
const jsScrollIntoViewIfOutside = `
	{
		const r = this.getBoundingClientRect();
		let x = r.x, y = r.y;
		for (let win = this.ownerDocument.defaultView; ; win = win.parent) {
			if (x < 0 || y < 0 || x + r.width > win.innerWidth || y + r.height > win.innerHeight) {
				this.scrollIntoView({ block: 'center', inline: 'center', behavior: 'instant' });
				break;
			}
			if (!win.frameElement) break;
			const o = frameOffset(win.frameElement);
			x += o.x;
			y += o.y;
		}
	}
`

// jsFrameProblem returns why reel cannot enter this element as a frame, or an empty string.
const jsFrameProblem = `function() {
	if (this.tagName !== 'IFRAME' && this.tagName !== 'FRAME') {
		return 'matched <' + this.tagName.toLowerCase() + '>, not an <iframe>';
	}
	if (this.contentDocument) return '';
	return 'is cross-origin or sandboxed without allow-same-origin' + (this.src ? ' (' + this.src + ')' : '') + '; reel can enter only same-origin frames';
}`

// jsPattern is the /pattern/flags form of a regular expression in a locator text value. The
// flags exclude g and y, which make RegExp.test keep state between calls.
const jsPattern = `/^\/(.+)\/([dimsuv]*)$/s`

const jsLocatorHelpers = jsViewRect + `
const norm = (s) => (s || '').replace(/\s+/g, ' ').trim();
// matcher returns a test for a locator text value. A /pattern/flags value is a regular
// expression; any other value must equal the text, or, with contains, appear in it ignoring case.
const matcher = (want, contains) => {
	const m = ` + jsPattern + `.exec(want);
	if (m) {
		const re = new RegExp(m[1], m[2]);
		return (t) => re.test(norm(t));
	}
	const w = norm(want), lw = w.toLowerCase();
	if (contains) return (t) => norm(t).toLowerCase().includes(lw);
	return (t) => norm(t) === w;
};
const textOf = (el) => el.innerText || el.textContent || '';
// up returns the parent in the rendered tree: the slot of a slotted element, the host of a
// shadow root, or the iframe of a frame document.
const up = (el) => el.assignedSlot || el.parentElement || el.parentNode?.host || el.ownerDocument.defaultView.frameElement;
const isOverlay = (el) => {
	let cur = el;
	while (cur && cur.nodeType === 1) {
		if (cur.id === '__cur' || cur.id === '__ring' || cur.id === '__hud') return true;
		cur = cur.parentElement;
	}
	return false;
};
const isAttached = (el) => !!el && el.nodeType === 1 && el.isConnected && !isOverlay(el);
const isVisible = (el) => {
	if (!isAttached(el)) return false;
	for (let cur = el; cur; cur = up(cur)) {
		if (cur.hidden || cur.hasAttribute('data-demo-hide')) return false;
		const st = cur.ownerDocument.defaultView.getComputedStyle(cur);
		if (st.display === 'none' || st.visibility === 'hidden' || st.visibility === 'collapse') return false;
	}
	const r = el.getBoundingClientRect();
	return r.width > 0 && r.height > 0;
};
const shown = attached ? isAttached : isVisible;
// elementsUnder returns the elements under node in shadow-including order: a host, then its
// shadow tree, then its children.
const elementsUnder = (node) => {
	const out = [];
	const visit = (n) => {
		for (const el of n.children) {
			out.push(el);
			if (el.shadowRoot) visit(el.shadowRoot);
			visit(el);
		}
	};
	if (node.shadowRoot) visit(node.shadowRoot);
	visit(node);
	return out;
};
// labelTest matches an element by a <label>, aria-label, or aria-labelledby. It collects the
// controls of matching <label> elements once, because el.labels scans the whole document.
const labelTest = (m) => {
	let controls;
	return (el) => {
		const aria = el.getAttribute('aria-label');
		if (aria !== null && m(aria)) return true;
		const lby = el.getAttribute('aria-labelledby');
		if (lby) {
			const scope = el.getRootNode();
			if (m(lby.trim().split(/\s+/).map(id => scope.getElementById(id)?.innerText || '').join(' '))) return true;
		}
		if (!controls) {
			const doc = this.nodeType === 9 ? this : this.ownerDocument;
			controls = new Set(elementsUnder(doc).filter(lb => lb.localName === 'label' && lb.control && m(textOf(lb))).map(lb => lb.control));
		}
		return controls.has(el);
	};
};
// tests lists a check for each field of spec that filters candidates. A role candidate also
// gets its accessible name.
const tests = [];
const attr = (tags, name, want) => {
	const m = matcher(want);
	tests.push((el) => el.matches(tags) && el.hasAttribute(name) && m(el.getAttribute(name)));
};
if (spec.TestID) tests.push((el) => el.getAttribute('data-testid') === spec.TestID);
if (spec.CSS) tests.push((el) => el.matches(spec.CSS));
if (spec.Role && spec.Name) { const m = matcher(spec.Name); tests.push((el, name) => m(name)); }
if (spec.Text) { const m = matcher(spec.Text); tests.push((el) => m(textOf(el))); }
if (spec.HasText) { const m = matcher(spec.HasText, true); tests.push((el) => m(textOf(el))); }
if (spec.Label) tests.push(labelTest(matcher(spec.Label)));
if (spec.Placeholder) attr('input, textarea', 'placeholder', spec.Placeholder);
if (spec.Title) attr('*', 'title', spec.Title);
if (spec.Alt) attr('img, area, input[type=image]', 'alt', spec.Alt);
const matches = (el, name) => el.nodeType === 1 && el !== this && tests.every(t => t(el, name)) && shown(el);
`

// jsFilterRoleCandidates returns the elements of the accessibility nodes that match spec.
// names holds the accessible name of each element.
const jsFilterRoleCandidates = `function(spec, attached, names, ...els) {` + jsLocatorHelpers + `
	return els.filter((el, i) => matches(el, names[i]));
}`

// jsQueryDOMCandidates returns the elements under this root (a document or an element) that
// match spec, in document order. It searches open shadow roots too, except with XPath.
const jsQueryDOMCandidates = `function(spec, attached) {` + jsLocatorHelpers + `
	const root = this;
	if (spec.XPath) {
		const doc = root.nodeType === 9 ? root : root.ownerDocument;
		// Only nodes inside the root count. An absolute path starts at the root element.
		const path = root.nodeType === 1 && spec.XPath.startsWith('/') ? '.' + spec.XPath : spec.XPath;
		const snap = doc.evaluate(path, root, null, XPathResult.ORDERED_NODE_SNAPSHOT_TYPE, null);
		const out = [];
		for (let i = 0; i < snap.snapshotLength; i++) {
			const el = snap.snapshotItem(i);
			if ((root.nodeType === 9 || root.contains(el)) && matches(el)) out.push(el);
		}
		return out;
	}
	const found = elementsUnder(root).filter(el => matches(el, ''));
	if (spec.CSS || spec.TestID || spec.Label || spec.Placeholder || spec.Title || spec.Alt) return found;
	// A text match keeps the deepest elements, so ancestors with the same text do not cause ambiguity.
	return found.filter(el => !found.some(other => other !== el && el.contains(other)));
}`

const jsDescribeCandidateArray = `function() {` + jsViewRect + `
	const norm = (s) => (s || '').replace(/\s+/g, ' ').trim();
	return this.map((el) => {
		const bits = [];
		if (el.id) bits.push('#' + el.id);
		const tid = el.getAttribute('data-testid');
		if (tid) bits.push('[data-testid="' + tid + '"]');
		const txt = norm(el.innerText || el.textContent || el.value || el.getAttribute('aria-label') || '');
		if (txt) bits.push('"' + (txt.length > 48 ? txt.slice(0, 48) + '...' : txt) + '"');
		return { rect: viewRect(el), tag: el.tagName.toLowerCase(), desc: bits.join(' ') || '(no text)' };
	});
}`
