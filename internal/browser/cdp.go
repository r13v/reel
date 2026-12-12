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
	cdpTimeout     = 10 * time.Second
	longCDPTimeout = 30 * time.Second
)

func call[P, R any](ctx context.Context, cmd cdp.Command[P, R], params P) (R, error) {
	return callWithin(ctx, cdpTimeout, cmd, params)
}

func callWithin[P, R any](ctx context.Context, d time.Duration, cmd cdp.Command[P, R], params P) (R, error) {
	ctx, cancel := context.WithTimeout(ctx, d)
	defer cancel()
	res, err := chromedp.Call(ctx, cmd, params)
	return res, timeoutErr(ctx, err, cmd.Method, d)
}

func callBrowser[P, R any](ctx context.Context, cmd cdp.Command[P, R], params P) (R, error) {
	ctx, cancel := context.WithTimeout(ctx, cdpTimeout)
	defer cancel()
	res, err := chromedp.CallBrowser(ctx, cmd, params)
	return res, timeoutErr(ctx, err, cmd.Method, cdpTimeout)
}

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
