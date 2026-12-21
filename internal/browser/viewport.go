package browser

import (
	"context"
	"encoding/binary"
	"fmt"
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
	outW, outH       int
	downscaled       bool
	dpr              float64
	scale            float64
}

func newScreen(vp scene.Viewport, windowDPR float64) screen {
	fw, fh := vp.FrameSize()
	w := int(math.Ceil(float64(fw) / windowDPR))
	h := int(math.Ceil(float64(fh) / windowDPR))
	outW, outH := vp.VideoSize()
	return screen{
		vp:      vp,
		windowW: w,
		windowH: h,
		outW:    outW,
		outH:    outH,
		dpr:     windowDPR,
		scale:   vp.DeviceScaleFactor / windowDPR,
	}
}

func (sc screen) withVideo(rv scene.ResolvedVideo) screen {
	srcW, srcH := sc.vp.VideoSize()
	sc.outW, sc.outH = rv.OutputSize(sc.vp)
	sc.downscaled = sc.outW < srcW || sc.outH < srcH
	return sc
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
	if sc.downscaled {
		fw, fh = sc.outW, sc.outH
	}
	dsf := float64(min(fw, fh)) / 1080
	return emulation.SetDeviceMetricsOverrideParams{
		Width:             int64(math.Ceil(float64(fw) / dsf)),
		Height:            int64(math.Ceil(float64(fh) / dsf)),
		DeviceScaleFactor: dsf,
		Scale:             dsf / sc.dpr,
	}
}

func (sc screen) overlayMetrics() emulation.SetDeviceMetricsOverrideParams {
	if !sc.downscaled {
		return sc.pageMetrics(false)
	}
	dsf := float64(sc.outW) / float64(sc.vp.Width)
	return emulation.SetDeviceMetricsOverrideParams{
		Width:             int64(sc.vp.Width),
		Height:            int64(sc.vp.Height),
		DeviceScaleFactor: dsf,
		Scale:             dsf / sc.dpr,
	}
}

func (sc screen) emulatesDevice() bool {
	return sc.vp != scene.DesktopViewport || sc.scale != 1
}

func decodeFrameSize(data []byte) (int, int, error) {
	if len(data) < 4 || data[0] != 0xFF || data[1] != 0xD8 {
		return 0, 0, fmt.Errorf("read captured frame: not a JPEG")
	}
	for i := 2; i+1 < len(data); {
		if data[i] != 0xFF {
			i++
			continue
		}
		for i < len(data) && data[i] == 0xFF {
			i++
		}
		if i >= len(data) {
			break
		}
		marker := data[i]
		i++
		if marker == 0xD9 || marker == 0xDA {
			break
		}
		if marker == 0x01 || (marker >= 0xD0 && marker <= 0xD7) {
			continue
		}
		if i+2 > len(data) {
			break
		}
		segLen := int(binary.BigEndian.Uint16(data[i : i+2]))
		if segLen < 2 || i+segLen > len(data) {
			break
		}
		if isJPEGSOF(marker) && segLen >= 7 {
			h := int(binary.BigEndian.Uint16(data[i+3 : i+5]))
			w := int(binary.BigEndian.Uint16(data[i+5 : i+7]))
			return w, h, nil
		}
		i += segLen
	}
	return 0, 0, fmt.Errorf("read captured frame: JPEG SOF marker not found")
}

func isJPEGSOF(marker byte) bool {
	return (marker >= 0xC0 && marker <= 0xC3) ||
		(marker >= 0xC5 && marker <= 0xC7) ||
		(marker >= 0xC9 && marker <= 0xCB) ||
		(marker >= 0xCD && marker <= 0xCF)
}

func (sc screen) checkFrameSize(fw, fh int) error {
	w, h := sc.outW, sc.outH
	if w <= 0 || h <= 0 {
		w, h = sc.vp.VideoSize()
	}
	if fw < w || fh < h {
		return fmt.Errorf("captured frame is %dx%d, smaller than the %dx%d video of the %dx%d viewport at deviceScaleFactor %g: "+
			"the Chrome window does not fit the screen, or Chrome on Linux does not scale the capture; record without --attach",
			fw, fh, w, h, sc.vp.Width, sc.vp.Height, sc.vp.DeviceScaleFactor)
	}
	return nil
}

func (sc screen) checkFrame(data []byte) error {
	fw, fh, err := decodeFrameSize(data)
	if err != nil {
		return err
	}
	return sc.checkFrameSize(fw, fh)
}

func (sc screen) isScaledFrame(fw, fh int, m *page.ScreencastFrameMetadata) bool {
	if sc.downscaled {
		return fw < sc.outW-1 || fh < sc.outH-1
	}
	return float64(fw) < math.Floor(m.DeviceWidth*sc.dpr) || float64(fh) < math.Floor(m.DeviceHeight*sc.dpr)
}

func (sc screen) inputPoint(x, y float64) (float64, float64) {
	return x * sc.scale, y * sc.scale
}
