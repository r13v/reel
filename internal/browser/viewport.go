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

// screen is how reel shows the scene device in a Chrome window. A screencast frame has the
// pixels of the window, so the window has the size of a video frame, and the emulated page is
// scaled to fill it from the top-left corner. Chrome can make the window larger, such as to its
// minimum width of 500, and the render crops the frames to the video.
type screen struct {
	vp scene.Viewport
	// windowW and windowH are the size of the window contents in window CSS pixels.
	windowW, windowH int
	// dpr is the device pixel ratio of the window.
	dpr float64
	// scale is the size of one emulated device pixel in window CSS pixels.
	scale float64
}

// newScreen fits vp to a window whose device pixel ratio is windowDPR: the deviceScaleFactor of
// vp in headless Chrome, and the ratio of the screen in a visible window, such as 2 on Retina.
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

// windowDPR reads the device pixel ratio of the window of the tab, before reel emulates a device in it.
func windowDPR(ctx context.Context) (float64, error) {
	dpr, err := run(ctx, cdpTimeout, "Runtime.evaluate", chromedp.Evaluate[float64](`devicePixelRatio`))
	if err != nil {
		return 0, fmt.Errorf("read the device pixel ratio of the Chrome window: %w", err)
	}
	return dpr, nil
}

// fitWindow sizes the window of the tab of ctx to the screen. Chrome resizes only a window in
// the normal state, and it opens a window maximized when the screen is smaller than the window.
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

// pageMetrics are the device metrics of the scene viewport. An overlay of the page has the
// viewport of the page, but not the mobile layout, which would zoom out a page without
// <meta name="viewport">.
func (sc screen) pageMetrics(mobile bool) emulation.SetDeviceMetricsOverrideParams {
	return emulation.SetDeviceMetricsOverrideParams{
		Width:             int64(sc.vp.Width),
		Height:            int64(sc.vp.Height),
		DeviceScaleFactor: sc.vp.DeviceScaleFactor,
		Mobile:            mobile,
		Scale:             sc.scale,
	}
}

// emulatePage sets the scene device in the page of ctx: its viewport, touch screen, and user agent.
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

// cardMetrics are the device metrics of a card or a diff slide: a viewport whose short side is
// 1080 CSS pixels, drawn at the frame size. The long side rounds up, so that the card covers the
// video. The slide CSS is in pixels of a 1920x1080 screen, which it is on the desktop.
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

// emulatesDevice reports whether a page loaded before reel set up its tab can differ from the
// page in the scene device: the device is not the desktop, or the window is not the viewport,
// such as a 960x540 window of a Retina screen for the 1920x1080 desktop.
func (sc screen) emulatesDevice() bool {
	return sc.vp != scene.DesktopViewport || sc.scale != 1
}

// checkFrame returns an error when the JPEG frame is smaller than the video. This happens only
// with --attach: the visible window does not fit the screen, or Chrome on Linux ignores the
// scale of the emulated device.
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

// scaledFrame reports whether Chrome scaled the JPEG frame down from the size in its metadata,
// which is in window CSS pixels. Chrome sometimes scales a frame to the emulated screen, such as
// a 500x640 window of a 320x640 viewport to 320x410, which the render cannot crop to the video.
func (sc screen) scaledFrame(data []byte, m *page.ScreencastFrameMetadata) (bool, error) {
	cfg, err := jpeg.DecodeConfig(bytes.NewReader(data))
	if err != nil {
		return false, fmt.Errorf("read captured frame: %w", err)
	}
	return float64(cfg.Width) < math.Floor(m.DeviceWidth*sc.dpr) || float64(cfg.Height) < math.Floor(m.DeviceHeight*sc.dpr), nil
}

// inputPoint converts a point in CSS pixels of the page to the point of an Input event, which
// is in CSS pixels of the window: the page is scaled to fill the window.
func (sc screen) inputPoint(x, y float64) (float64, float64) {
	return x * sc.scale, y * sc.scale
}
