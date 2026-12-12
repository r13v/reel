package browser

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/chromedp/cdproto/cdp"
	"github.com/chromedp/chromedp"
)

const (
	// cdpTimeout bounds one CDP call, so a stalled tab fails the step instead of hanging it.
	cdpTimeout = 10 * time.Second
	// longCDPTimeout bounds the calls that wait for the page: navigation, js actions,
	// and animated scrolls.
	longCDPTimeout = 30 * time.Second
)

// The first call on a new chromedp context starts the browser or opens the tab and binds
// its life to the context of that call. Make that call with chromedp directly, not with
// these helpers, because their timeout would close the browser or the tab.

// call runs cmd on the tab of ctx within cdpTimeout.
func call[P, R any](ctx context.Context, cmd cdp.Command[P, R], params P) (R, error) {
	return callWithin(ctx, cdpTimeout, cmd, params)
}

// callWithin runs cmd on the tab of ctx within d.
func callWithin[P, R any](ctx context.Context, d time.Duration, cmd cdp.Command[P, R], params P) (R, error) {
	ctx, cancel := context.WithTimeout(ctx, d)
	defer cancel()
	res, err := chromedp.Call(ctx, cmd, params)
	return res, timeoutErr(ctx, err, cmd.Method, d)
}

// callBrowser runs cmd on the browser of ctx within cdpTimeout.
func callBrowser[P, R any](ctx context.Context, cmd cdp.Command[P, R], params P) (R, error) {
	ctx, cancel := context.WithTimeout(ctx, cdpTimeout)
	defer cancel()
	res, err := chromedp.CallBrowser(ctx, cmd, params)
	return res, timeoutErr(ctx, err, cmd.Method, cdpTimeout)
}

// run runs the chromedp action a, named name in errors, on the tab of ctx within d.
func run[T any](ctx context.Context, d time.Duration, name string, a chromedp.Action[T]) (T, error) {
	ctx, cancel := context.WithTimeout(ctx, d)
	defer cancel()
	res, err := chromedp.Run(ctx, a)
	return res, timeoutErr(ctx, err, name, d)
}

func timeoutErr(ctx context.Context, err error, name string, d time.Duration) error {
	if err != nil && errors.Is(ctx.Err(), context.DeadlineExceeded) {
		return fmt.Errorf("CDP %s timed out after %s: %w", name, d, context.DeadlineExceeded)
	}
	return err
}
