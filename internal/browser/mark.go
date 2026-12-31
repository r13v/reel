package browser

import (
	"fmt"
	"time"

	"github.com/r13v/reel/internal/media"
	"github.com/r13v/reel/internal/scene"
)

func (s *Session) markInput() {
	if s.inputAt.IsZero() {
		s.inputAt = time.Now()
	}
}

func (r *screencastRecorder) markAction(bi int, kind, target string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	at := r.sess.inputAt
	if at.IsZero() {
		at = r.sess.actionStart
	}
	origin := r.beatStartWall.Add(r.beatSkipped)
	r.results[bi].Actions = append(r.results[bi].Actions, media.ActionMark{
		Kind: kind, Target: target, Input: max(at.Sub(origin), 0), End: time.Since(origin),
	})
}

func describeAction(a scene.Action) (kind, target string) {
	for _, p := range []struct {
		kind string
		act  *scene.PointerAction
	}{{"click", a.Click}, {"dblclick", a.DblClick}, {"hover", a.Hover}} {
		if p.act != nil {
			return p.kind, formatLocator(p.act.Locator)
		}
	}
	switch {
	case a.Goto != "":
		return "goto", a.Goto
	case a.Back != nil:
		return "back", ""
	case a.Reload != nil:
		return "reload", ""
	case a.Move != nil:
		return "move", fmt.Sprintf("(%.0f, %.0f)", *a.Move.X, *a.Move.Y)
	case a.Type != nil:
		return "type", formatLocator(a.Type.Into)
	case a.Fill != nil:
		return "fill", formatLocator(a.Fill.Into)
	case a.Check != nil:
		return "check", formatLocator(*a.Check)
	case a.Uncheck != nil:
		return "uncheck", formatLocator(*a.Uncheck)
	case a.Key != "":
		return "key", a.Key
	case a.Select != nil:
		return "select", formatLocator(a.Select.In)
	case a.Drag != nil:
		return "drag", formatLocator(a.Drag.From)
	case a.Scroll != nil:
		if a.Scroll.Target != nil {
			return "scroll", formatLocator(*a.Scroll.Target)
		}
		return "scroll", ""
	case a.Wheel != nil:
		if a.Wheel.HasAnchor() {
			return "wheel", formatLocator(a.Wheel.Locator)
		}
		return "wheel", ""
	case a.Upload != nil:
		return "upload", formatLocator(a.Upload.Into)
	}
	return "", ""
}
