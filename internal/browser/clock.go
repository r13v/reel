package browser

import (
	"context"
	_ "embed"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"time"

	"github.com/chromedp/cdproto/page"
	cdpruntime "github.com/chromedp/cdproto/runtime"

	"github.com/r13v/reel/internal/scene"
)

//go:embed clock.js
var clockJS string

// clockState is the page clock of a scene: the page time is the real time plus offset.
type clockState struct {
	offset time.Duration
}

// installClock starts the page clock at start for the documents that load from now on.
func (s *Session) installClock(start time.Time) error {
	s.clock = &clockState{offset: time.Until(start)}
	return s.updateClockScripts()
}

// updateClockScripts makes the new documents of every attached tab start at the current offset.
func (s *Session) updateClockScripts() error {
	// No CDP call may run under tabsMu: the tab listener takes it on the goroutine that reads
	// the replies.
	s.tabsMu.Lock()
	tabs := slices.Clone(s.tabs)
	s.tabsMu.Unlock()
	for _, t := range tabs {
		if t.ctx == nil {
			continue
		}
		if err := s.addClockScript(t); err != nil {
			return err
		}
	}
	return nil
}

// addClockScript sets the page clock script of the new documents of t.
func (s *Session) addClockScript(t *tab) error {
	if t.clockScript != "" {
		if _, err := call(t.ctx, page.RemoveScriptToEvaluateOnNewDocument, page.RemoveScriptToEvaluateOnNewDocumentParams{
			Identifier: t.clockScript,
		}); err != nil {
			return fmt.Errorf("remove page clock script: %w", err)
		}
	}
	res, err := call(t.ctx, page.AddScriptToEvaluateOnNewDocument, page.AddScriptToEvaluateOnNewDocumentParams{
		Source: "window.__reelClockOffset = " + clockOffsetJS(s.clock.offset) + ";\n" + clockJS,
	})
	if err != nil {
		return fmt.Errorf("install page clock script: %w", err)
	}
	t.clockScript = res.Identifier
	return nil
}

func clockOffsetJS(d time.Duration) string {
	return strconv.FormatFloat(float64(d)/float64(time.Millisecond), 'f', -1, 64)
}

// runClock moves the page clock forward and runs the timers that come due.
func (s *Session) runClock(ctx context.Context, c scene.ClockAction) error {
	if s.clock == nil {
		return errors.New("clock action needs a scene clock: add clock: {start: ...} to the scene")
	}
	s.clock.offset += c.Advance.Duration
	if err := s.updateClockScripts(); err != nil {
		return err
	}
	return s.syncClock(ctx)
}

// syncClock moves the clock of the active document to the current offset.
func (s *Session) syncClock(ctx context.Context) error {
	callCtx, cancel := s.bindContext(ctx)
	defer cancel()
	res, err := callWithin(callCtx, longCDPTimeout, cdpruntime.Evaluate, cdpruntime.EvaluateParams{
		Expression: "window.__reelClock.sync(" + clockOffsetJS(s.clock.offset) + ")",
	})
	if err != nil {
		return fmt.Errorf("advance page clock: %w", err)
	}
	if res.ExceptionDetails != nil {
		return fmt.Errorf("advance page clock: %s", exceptionText(res.ExceptionDetails))
	}
	return nil
}
