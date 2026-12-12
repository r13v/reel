package browser

import (
	"bytes"
	"context"
	"fmt"
	"image/jpeg"
	"math"

	cdpbrowser "github.com/chromedp/cdproto/browser"
	"github.com/chromedp/cdproto/emulation"
	"github.com/chromedp/cdproto/page"
	"github.com/chromedp/chromedp"

	"github.com/r13v/reel/internal/scene"
)

type screen struct {
	vp               scene.Viewport
	windowW, windowH int
	dpr              float64
	scale            float64
}

func newScreen(vp scene.Viewport, windowDPR float64) screen {
	fw, fh := vp.FrameSize()
	w := int(math.Ceil(float64(fw) / windowDPR))
	h := int(math.Ceil(float64(fh) / windowDPR))
	return screen{
		vp:      vp,
		windowW: w,
		windowH: h,
		dpr:     windowDPR,
		scale:   vp.DeviceScaleFactor / windowDPR,
	}
}

func windowDPR(ctx context.Context) (float64, error) {
	dpr, err := run(ctx, cdpTimeout, "Runtime.evaluate", chromedp.Evaluate[float64](`devicePixelRatio`))
	if err != nil {
		return 0, fmt.Errorf("read the device pixel ratio of the Chrome window: %w", err)
	}
	return dpr, nil
}

func (sc screen) fitWindow(ctx context.Context) error {
	win, err := callBrowser(ctx, cdpbrowser.GetWindowForTarget, cdpbrowser.GetWindowForTargetParams{
		TargetID: chromedp.FromContext(ctx).Target.TargetID,
	})
	if err != nil {
		return fmt.Errorf("get Chrome window for target: %w", err)
	}
	if win.Bounds.WindowState != cdpbrowser.WindowStateNormal {
		if _, err := callBrowser(ctx, cdpbrowser.SetWindowBounds, cdpbrowser.SetWindowBoundsParams{
			WindowID: win.WindowID,
			Bounds:   &cdpbrowser.Bounds{WindowState: cdpbrowser.WindowStateNormal},
		}); err != nil {
			return fmt.Errorf("restore Chrome window from %s state: %w", win.Bounds.WindowState, err)
		}
	}
	if _, err := callBrowser(ctx, cdpbrowser.SetContentsSize, cdpbrowser.SetContentsSizeParams{
		WindowID: win.WindowID,
		Width:    int64(sc.windowW),
		Height:   int64(sc.windowH),
	}); err != nil {
		return fmt.Errorf("set Chrome contents size to %dx%d: %w", sc.windowW, sc.windowH, err)
	}
	return nil
}

func (sc screen) pageMetrics(mobile bool) emulation.SetDeviceMetricsOverrideParams {
	return emulation.SetDeviceMetricsOverrideParams{
		Width:             int64(sc.vp.Width),
		Height:            int64(sc.vp.Height),
		DeviceScaleFactor: sc.vp.DeviceScaleFactor,
		Mobile:            mobile,
		Scale:             sc.scale,
	}
}

func (sc screen) emulatePage(ctx context.Context) error {
	if _, err := call(ctx, emulation.SetDeviceMetricsOverride, sc.pageMetrics(sc.vp.IsMobile)); err != nil {
		return fmt.Errorf("emulate the %dx%d viewport: %w", sc.vp.Width, sc.vp.Height, err)
	}
	if sc.vp.HasTouch {
		if _, err := call(ctx, emulation.SetTouchEmulationEnabled, emulation.SetTouchEmulationEnabledParams{
			Enabled: true, MaxTouchPoints: 5,
		}); err != nil {
			return fmt.Errorf("emulate a touch screen: %w", err)
		}
	}
	if sc.vp.UserAgent != "" {
		if _, err := call(ctx, emulation.SetUserAgentOverride, emulation.SetUserAgentOverrideParams{
			UserAgent: sc.vp.UserAgent,
		}); err != nil {
			return fmt.Errorf("set the user agent: %w", err)
		}
	}
	return nil
}

func (sc screen) cardMetrics() emulation.SetDeviceMetricsOverrideParams {
	fw, fh := sc.vp.FrameSize()
	dsf := float64(min(fw, fh)) / 1080
	return emulation.SetDeviceMetricsOverrideParams{
		Width:             int64(math.Ceil(float64(fw) / dsf)),
		Height:            int64(math.Ceil(float64(fh) / dsf)),
		DeviceScaleFactor: dsf,
		Scale:             dsf / sc.dpr,
	}
}

func (sc screen) emulatesDevice() bool {
	return sc.vp != scene.DesktopViewport || sc.scale != 1
}

func (sc screen) checkFrame(data []byte) error {
	cfg, err := jpeg.DecodeConfig(bytes.NewReader(data))
	if err != nil {
		return fmt.Errorf("read captured frame: %w", err)
	}
	if w, h := sc.vp.VideoSize(); cfg.Width < w || cfg.Height < h {
		return fmt.Errorf("captured frame is %dx%d, smaller than the %dx%d video of the %dx%d viewport at deviceScaleFactor %g: "+
			"the Chrome window does not fit the screen, or Chrome on Linux does not scale the capture; record without --attach",
			cfg.Width, cfg.Height, w, h, sc.vp.Width, sc.vp.Height, sc.vp.DeviceScaleFactor)
	}
	return nil
}

func (sc screen) scaledFrame(data []byte, m *page.ScreencastFrameMetadata) (bool, error) {
	cfg, err := jpeg.DecodeConfig(bytes.NewReader(data))
	if err != nil {
		return false, fmt.Errorf("read captured frame: %w", err)
	}
	return float64(cfg.Width) < math.Floor(m.DeviceWidth*sc.dpr) || float64(cfg.Height) < math.Floor(m.DeviceHeight*sc.dpr), nil
}

func (sc screen) inputPoint(x, y float64) (float64, float64) {
	return x * sc.scale, y * sc.scale
}
