package browser

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/chromedp/cdproto/input"
	"github.com/chromedp/cdproto/page"
	"github.com/chromedp/cdproto/target"
	"github.com/chromedp/chromedp"

	"github.com/r13v/reel/internal/scene"
)

// tab is a page of the scene. ctx is nil until reel first switches to the tab.
type tab struct {
	id          target.ID
	ctx         context.Context //nolint:containedctx // chromedp models the live CDP tab handle as a context.Context
	cancel      context.CancelFunc
	clockScript page.ScriptIdentifier // the page clock script of new documents, if any
}

// tabWaitTimeout bounds the wait of a tab action for its tab to open.
const tabWaitTimeout = 10 * time.Second

// watchNewTabs adds each page that a tab of the scene opens, such as a target="_blank" link,
// to s.tabs in the order they open, and removes the tabs that close.
func (s *Session) watchNewTabs() error {
	return chromedp.Listen(s.tabs[0].ctx, func(ev any) {
		s.tabsMu.Lock()
		defer s.tabsMu.Unlock()
		switch e := ev.(type) {
		case *target.EventTargetCreated:
			info := e.TargetInfo
			if info.Type == "page" && s.tabIndex(info.OpenerID) >= 0 && s.tabIndex(info.TargetID) < 0 {
				s.tabs = append(s.tabs, &tab{id: info.TargetID})
			}
		case *target.EventTargetDestroyed:
			if i := s.tabIndex(e.TargetID); i > 0 {
				s.tabs = slices.Delete(s.tabs, i, i+1)
			}
		}
	})
}

// tabIndex returns the index of the tab with id in s.tabs, or -1. The caller holds s.tabsMu.
func (s *Session) tabIndex(id target.ID) int {
	return slices.IndexFunc(s.tabs, func(t *tab) bool { return t.id == id })
}

// runTab makes the tab of ta the active one: the actions, the overlay, the page clock, and
// the recording move to it.
func (s *Session) runTab(ctx context.Context, ta scene.TabAction) error {
	t, err := s.waitTab(ctx, ta)
	if err != nil {
		return err
	}
	if t == s.active {
		return nil
	}
	if t.ctx == nil {
		if err := s.attachTab(t); err != nil { //nolint:contextcheck // the tab lives as long as the session, not as this action
			return err
		}
	}
	return s.switchTab(ctx, t)
}

// waitTab returns the tab that ta names, and waits for it to open.
func (s *Session) waitTab(ctx context.Context, ta scene.TabAction) (*tab, error) {
	deadline := time.Now().Add(tabWaitTimeout)
	for {
		s.tabsMu.Lock()
		tabs := slices.Clone(s.tabs)
		s.tabsMu.Unlock()

		var urls []string
		if ta.Index > 0 && ta.Index <= len(tabs) {
			return tabs[ta.Index-1], nil
		}
		if ta.URL != "" {
			callCtx, cancel := s.bindContext(ctx)
			for _, t := range tabs {
				info, err := callBrowser(callCtx, target.GetTargetInfo, target.GetTargetInfoParams{TargetID: t.id})
				if err != nil {
					cancel()
					return nil, fmt.Errorf("tab: read the URL of a tab: %w", err)
				}
				if urlMatches(info.TargetInfo.URL, ta.URL) {
					cancel()
					return t, nil
				}
				urls = append(urls, info.TargetInfo.URL)
			}
			cancel()
		}
		if time.Now().After(deadline) {
			if ta.URL != "" {
				return nil, fmt.Errorf("tab: no tab with url %q after %s; open tabs: %s", ta.URL, tabWaitTimeout, strings.Join(urls, ", "))
			}
			return nil, fmt.Errorf("tab: no tab %d after %s; the scene has %d tabs", ta.Index, tabWaitTimeout, len(tabs))
		}
		if err := sleepCtx(ctx, 100*time.Millisecond); err != nil {
			return nil, err
		}
	}
}

// attachTab connects reel to tab t, which loaded its document before reel could set it up.
// chromedp cannot set up a tab before its first load: it drops the messages of auto-attached
// child sessions, browser-level auto-attach is flat-only, and Chrome refuses
// Target.sendMessageToTarget for flat sessions.
// The overlay goes into that document. A scene clock or device needs a reload: the timers of
// the page scripts must be the timers of the clock from the start, and the page must load
// with the viewport, the touch screen, and the user agent of the device.
func (s *Session) attachTab(t *tab) error {
	tctx, cancel := chromedp.NewContext(s.tabs[0].ctx, chromedp.WithTargetID(t.id))
	// The first call binds the tab to tctx, so it goes through chromedp directly.
	if err := chromedp.Do(tctx); err != nil {
		cancel()
		return fmt.Errorf("tab: attach: %w", err)
	}
	t.ctx, t.cancel = tctx, cancel
	if err := s.prepareTab(t); err != nil {
		return fmt.Errorf("tab: %w", err)
	}
	if err := s.screen.fitWindow(tctx); err != nil {
		return fmt.Errorf("tab: %w", err)
	}
	if s.clock != nil || s.screen.emulatesDevice() {
		if _, err := run(tctx, longCDPTimeout, "Page.reload", chromedp.Reload()); err != nil {
			return fmt.Errorf("tab: reload to install the page clock and the device: %w", err)
		}
		return nil
	}
	script, err := s.overlayScript()
	if err != nil {
		return err
	}
	if _, err := run(tctx, cdpTimeout, "Runtime.evaluate", chromedp.Evaluate[any](script)); err != nil {
		return fmt.Errorf("tab: install the overlay: %w", err)
	}
	return nil
}

// switchTab makes the attached tab t the active one.
func (s *Session) switchTab(ctx context.Context, t *tab) error {
	if s.screencast != nil {
		if err := s.screencast.detach(); err != nil {
			return err
		}
	}
	s.ctx, s.active = t.ctx, t
	callCtx, cancel := s.bindContext(ctx)
	defer cancel()
	if _, err := callBrowser(callCtx, target.ActivateTarget, target.ActivateTargetParams{TargetID: t.id}); err != nil {
		return fmt.Errorf("tab: activate: %w", err)
	}
	if s.screencast != nil {
		if err := s.screencast.attach(ctx); err != nil {
			return err
		}
	}
	if err := s.waitDocumentComplete(ctx); err != nil {
		return err
	}
	if s.clock != nil {
		if err := s.syncClock(ctx); err != nil {
			return err
		}
	}
	if err := s.verifyOverlay(); err != nil {
		return err
	}
	if s.screen.vp.HasTouch {
		return nil
	}
	return s.mouse(callCtx, input.DispatchMouseEventParams{Type: input.DispatchMouseEventTypeMouseMoved})
}
