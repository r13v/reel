package browser

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync/atomic"

	"github.com/chromedp/cdproto/accessibility"
	"github.com/chromedp/cdproto/cdp"
	"github.com/chromedp/cdproto/dom"
	cdpruntime "github.com/chromedp/cdproto/runtime"

	"github.com/r13v/reel/internal/scene"
)

// Rect is a viewport-relative bounding rectangle in CSS pixels (1920x1080).
type Rect struct {
	X float64 `json:"x"`
	Y float64 `json:"y"`
	W float64 `json:"w"`
	H float64 `json:"h"`
}

// Center returns the midpoint of the rectangle.
func (r Rect) Center() (float64, float64) {
	return r.X + r.W/2, r.Y + r.H/2
}

// Element represents a uniquely resolved visible DOM element.
type Element struct {
	ObjectID cdpruntime.RemoteObjectID
	Rect     Rect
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
	Visible bool   `json:"visible"`
	Match   bool   `json:"match"`
	Rect    Rect   `json:"rect"`
	Tag     string `json:"tag"`
	Desc    string `json:"desc"`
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
	el, err := s.resolveWithGroup(callCtx, loc, group, attached)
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

	rootID, err := s.resolveRoot(callCtx, loc.Within, group, false)
	if err != nil {
		if errors.Is(err, errZeroVisible) {
			return 0, nil
		}
		return 0, err
	}
	if loc.Role != "" {
		cands, err := s.queryByRole(callCtx, rootID, loc, group, false)
		if err != nil {
			return 0, err
		}
		return len(cands), nil
	}
	_, metas, err := s.queryByDOM(callCtx, rootID, loc, group, false)
	if err != nil {
		return 0, err
	}
	return len(metas), nil
}

func (s *Session) resolveRoot(callCtx context.Context, within *scene.Locator, group string, attached bool) (cdpruntime.RemoteObjectID, error) {
	if within != nil {
		parent, err := s.resolveWithGroup(callCtx, *within, group, attached)
		if err != nil {
			return "", fmt.Errorf("within: %w", err)
		}
		return parent.ObjectID, nil
	}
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
	return res.Result.ObjectID, nil
}

type resolvedCandidate struct {
	objectID cdpruntime.RemoteObjectID
	meta     candidateMeta
}

func (s *Session) resolveWithGroup(callCtx context.Context, loc scene.Locator, group string, attached bool) (*Element, error) {
	rootID, err := s.resolveRoot(callCtx, loc.Within, group, attached)
	if err != nil {
		return nil, err
	}

	if loc.Role != "" {
		cands, err := s.queryByRole(callCtx, rootID, loc, group, attached)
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

	arrObjID, metas, err := s.queryByDOM(callCtx, rootID, loc, group, attached)
	if err != nil {
		return nil, err
	}
	idx, err := pickCandidateIndex(loc, metas, attached)
	if err != nil {
		return nil, err
	}

	elemRes, err := call(callCtx, cdpruntime.CallFunctionOn, cdpruntime.CallFunctionOnParams{
		ObjectID:            arrObjID,
		FunctionDeclaration: `function(i) { return this[i]; }`,
		Arguments:           []*cdpruntime.CallArgument{{Value: mustJSON(idx)}},
		ObjectGroup:         group,
	})
	if err != nil {
		return nil, fmt.Errorf("select matched element %s: %w", formatLocator(loc), err)
	}
	if elemRes.ExceptionDetails != nil {
		return nil, fmt.Errorf("select matched element %s: %s", formatLocator(loc), elemRes.ExceptionDetails.Text)
	}
	chosen := metas[idx]
	return &Element{
		ObjectID: elemRes.Result.ObjectID,
		Rect:     chosen.Rect,
		Tag:      chosen.Tag,
		Desc:     chosen.Desc,
	}, nil
}

func (s *Session) queryByRole(callCtx context.Context, rootID cdpruntime.RemoteObjectID, loc scene.Locator, group string, attached bool) ([]resolvedCandidate, error) {
	axRes, err := call(callCtx, accessibility.QueryAXTree, accessibility.QueryAXTreeParams{
		ObjectID:       rootID,
		Role:           loc.Role,
		AccessibleName: loc.Name,
	})
	if err != nil {
		return nil, fmt.Errorf("Accessibility.queryAXTree(%s): %w", formatLocator(loc), err)
	}

	seen := make(map[cdp.BackendNodeID]bool)
	var out []resolvedCandidate
	specJSON := mustJSON(loc)
	retByVal := true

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

		metaRes, err := call(callCtx, cdpruntime.CallFunctionOn, cdpruntime.CallFunctionOnParams{
			ObjectID:            domRes.Object.ObjectID,
			FunctionDeclaration: jsInspectSingleElement,
			Arguments:           []*cdpruntime.CallArgument{{Value: specJSON}, {Value: mustJSON(attached)}},
			ReturnByValue:       &retByVal,
		})
		if err != nil || metaRes.ExceptionDetails != nil || metaRes.Result == nil {
			continue
		}
		var meta candidateMeta
		if err := json.Unmarshal(metaRes.Result.Value, &meta); err != nil {
			continue
		}
		if meta.Match {
			out = append(out, resolvedCandidate{
				objectID: domRes.Object.ObjectID,
				meta:     meta,
			})
		}
	}
	return out, nil
}

func (s *Session) queryByDOM(callCtx context.Context, rootID cdpruntime.RemoteObjectID, loc scene.Locator, group string, attached bool) (cdpruntime.RemoteObjectID, []candidateMeta, error) {
	specJSON := mustJSON(loc)
	arrRes, err := call(callCtx, cdpruntime.CallFunctionOn, cdpruntime.CallFunctionOnParams{
		ObjectID:            rootID,
		FunctionDeclaration: jsQueryDOMCandidates,
		Arguments:           []*cdpruntime.CallArgument{{Value: specJSON}, {Value: mustJSON(attached)}},
		ObjectGroup:         group,
	})
	if err != nil {
		return "", nil, fmt.Errorf("query locator %s: %w", formatLocator(loc), err)
	}
	if arrRes.ExceptionDetails != nil {
		return "", nil, fmt.Errorf("query locator %s: %s", formatLocator(loc), arrRes.ExceptionDetails.Text)
	}

	retByVal := true
	metaRes, err := call(callCtx, cdpruntime.CallFunctionOn, cdpruntime.CallFunctionOnParams{
		ObjectID:            arrRes.Result.ObjectID,
		FunctionDeclaration: jsDescribeCandidateArray,
		ReturnByValue:       &retByVal,
	})
	if err != nil {
		return "", nil, fmt.Errorf("describe locator candidates %s: %w", formatLocator(loc), err)
	}
	if metaRes.ExceptionDetails != nil {
		return "", nil, fmt.Errorf("describe locator candidates %s: %s", formatLocator(loc), metaRes.ExceptionDetails.Text)
	}
	var metas []candidateMeta
	if err := json.Unmarshal(metaRes.Result.Value, &metas); err != nil {
		return "", nil, fmt.Errorf("unmarshal locator candidates: %w", err)
	}
	return arrRes.Result.ObjectID, metas, nil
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
	if len(metas) > 1 {
		return -1, notReadyError{fmt.Errorf("locator %s matched %d %s elements (must match exactly 1; refine locator or set nth)%s",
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
	if loc.Within != nil {
		parts = append(parts, "within="+formatLocator(*loc.Within))
	}
	if loc.Role != "" {
		parts = append(parts, fmt.Sprintf("role=%q", loc.Role))
	}
	if loc.Name != "" {
		parts = append(parts, fmt.Sprintf("name=%q", loc.Name))
	}
	if loc.TestID != "" {
		parts = append(parts, fmt.Sprintf("testid=%q", loc.TestID))
	}
	if loc.Label != "" {
		parts = append(parts, fmt.Sprintf("label=%q", loc.Label))
	}
	if loc.Text != "" {
		parts = append(parts, fmt.Sprintf("text=%q", loc.Text))
	}
	if loc.CSS != "" {
		parts = append(parts, fmt.Sprintf("css=%q", loc.CSS))
	}
	if loc.Nth != nil {
		parts = append(parts, fmt.Sprintf("nth=%d", *loc.Nth))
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

// CurrentRect reads el's current viewport bounding rect without scrolling.
func (s *Session) CurrentRect(el *Element) (Rect, error) {
	retByVal := true
	res, err := call(s.ctx, cdpruntime.CallFunctionOn, cdpruntime.CallFunctionOnParams{
		ObjectID: el.ObjectID,
		FunctionDeclaration: `function() {
			const r = this.getBoundingClientRect();
			return { x: r.x, y: r.y, w: r.width, h: r.height };
		}`,
		ReturnByValue: &retByVal,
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

// RefreshRect scrolls el into view if outside the viewport and returns its fresh bounding rect.
func (s *Session) RefreshRect(el *Element) (Rect, error) {
	retByVal := true
	res, err := call(s.ctx, cdpruntime.CallFunctionOn, cdpruntime.CallFunctionOnParams{
		ObjectID: el.ObjectID,
		FunctionDeclaration: `function() {` + jsScrollIntoViewIfOutside + `
			const r = this.getBoundingClientRect();
			return { x: r.x, y: r.y, w: r.width, h: r.height };
		}`,
		ReturnByValue: &retByVal,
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

// jsScrollIntoViewIfOutside centers this element in the view when part of it is outside the viewport.
const jsScrollIntoViewIfOutside = `
	{
		const r = this.getBoundingClientRect();
		if (r.top < 0 || r.left < 0 || r.bottom > window.innerHeight || r.right > window.innerWidth) {
			this.scrollIntoView({ block: 'center', inline: 'center', behavior: 'instant' });
		}
	}
`

const jsLocatorHelpers = `
const norm = (s) => (s || '').replace(/\s+/g, ' ').trim();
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
	if (!el || el.nodeType !== 1 || !el.isConnected || isOverlay(el)) return false;
	if (el.closest('[data-demo-hide]')) return false;
	let cur = el;
	while (cur && cur.nodeType === 1) {
		if (cur.hidden) return false;
		const st = getComputedStyle(cur);
		if (st.display === 'none' || st.visibility === 'hidden' || st.visibility === 'collapse') return false;
		cur = cur.parentElement;
	}
	const r = el.getBoundingClientRect();
	return r.width > 0 && r.height > 0;
};
const describe = (el) => {
	const bits = [];
	if (el.id) bits.push('#' + el.id);
	const tid = el.getAttribute('data-testid');
	if (tid) bits.push('[data-testid="' + tid + '"]');
	const txt = norm(el.innerText || el.textContent || el.value || el.getAttribute('aria-label') || '');
	if (txt) bits.push('"' + (txt.length > 48 ? txt.slice(0, 48) + '...' : txt) + '"');
	return bits.join(' ') || '(no text)';
};
const matchesExtra = (el, spec) => {
	if (spec.TestID && el.getAttribute('data-testid') !== spec.TestID) return false;
	if (spec.CSS && !el.matches(spec.CSS)) return false;
	if (spec.Text && norm(el.innerText || el.textContent || '') !== norm(spec.Text)) return false;
	if (spec.Label) {
		const target = norm(spec.Label);
		const aria = norm(el.getAttribute('aria-label'));
		let ok = aria === target;
		if (!ok && el.labels) {
			for (const lb of el.labels) {
				if (norm(lb.innerText || lb.textContent) === target) { ok = true; break; }
			}
		}
		if (!ok) {
			const lby = el.getAttribute('aria-labelledby');
			if (lby) {
				const joined = norm(lby.split(/\s+/).map(id => document.getElementById(id)?.innerText || '').join(' '));
				if (joined === target) ok = true;
			}
		}
		if (!ok) return false;
	}
	return true;
};
`

const jsInspectSingleElement = `function(spec, attached) {` + jsLocatorHelpers + `
	const el = this;
	if (!el || el.nodeType !== 1) return { visible: false, match: false };
	const vis = attached ? isAttached(el) : isVisible(el);
	const r = el.getBoundingClientRect();
	return {
		visible: vis,
		match: vis && matchesExtra(el, spec),
		rect: { x: r.x, y: r.y, w: r.width, h: r.height },
		tag: el.tagName.toLowerCase(),
		desc: describe(el)
	};
}`

const jsQueryDOMCandidates = `function(spec, attached) {` + jsLocatorHelpers + `
	const shown = (el) => attached ? isAttached(el) : isVisible(el);
	const root = this;
	const doc = root.nodeType === 9 ? root : root.ownerDocument;
	const dedup = (list) => {
		const out = [];
		const seen = new Set();
		for (const el of list) {
			if (!el || el.nodeType !== 1 || seen.has(el)) continue;
			seen.add(el);
			out.push(el);
		}
		return out;
	};

	let pool = [];
	if (spec.CSS) {
		pool = Array.from(root.querySelectorAll(spec.CSS));
	} else if (spec.TestID) {
		pool = Array.from(root.querySelectorAll('[data-testid]')).filter(el => el.getAttribute('data-testid') === spec.TestID);
	} else if (spec.Label) {
		const target = norm(spec.Label);
		const found = [];
		for (const lb of root.querySelectorAll('label')) {
			if (norm(lb.innerText || lb.textContent) === target && lb.control) {
				if (root.nodeType === 9 || root.contains(lb.control)) found.push(lb.control);
			}
		}
		for (const el of root.querySelectorAll('[aria-label]')) {
			if (norm(el.getAttribute('aria-label')) === target) found.push(el);
		}
		for (const el of root.querySelectorAll('[aria-labelledby]')) {
			const ids = (el.getAttribute('aria-labelledby') || '').trim().split(/\s+/);
			const joined = norm(ids.map(id => doc.getElementById(id)?.innerText || '').join(' '));
			if (joined === target) found.push(el);
		}
		pool = dedup(found);
	} else if (spec.Text) {
		const target = norm(spec.Text);
		const all = Array.from(root.querySelectorAll('*')).filter(el => {
			if (!shown(el)) return false;
			return norm(el.innerText || el.textContent || '') === target;
		});
		// Keep deepest matching elements so ancestors containing the same text do not cause ambiguity.
		pool = all.filter(el => !all.some(other => other !== el && el.contains(other)));
	}

	return dedup(pool).filter(el => shown(el) && matchesExtra(el, spec));
}`

const jsDescribeCandidateArray = `function() {` + jsLocatorHelpers + `
	return this.map((el) => {
		const r = el.getBoundingClientRect();
		return {
			visible: true,
			match: true,
			rect: { x: r.x, y: r.y, w: r.width, h: r.height },
			tag: el.tagName.toLowerCase(),
			desc: describe(el)
		};
	});
}`
