package scene

import (
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
)

// devicesJSON is the device list of Playwright (see devices.NOTICE).
//
//go:embed devices.json
var devicesJSON []byte

// Emulation sets the device that the scene emulates, with the names and the meaning of the
// Playwright context options. Device picks a Playwright device; the other fields override it.
type Emulation struct {
	Device            string   `yaml:"device,omitempty"`
	Viewport          *Size    `yaml:"viewport,omitempty"`
	DeviceScaleFactor *float64 `yaml:"deviceScaleFactor,omitempty"`
	IsMobile          *bool    `yaml:"isMobile,omitempty"`
	HasTouch          *bool    `yaml:"hasTouch,omitempty"`
	UserAgent         string   `yaml:"userAgent,omitempty"`
}

// Size is a width and a height in CSS pixels.
type Size struct {
	Width  int `json:"width" yaml:"width"`
	Height int `json:"height" yaml:"height"`
}

// Viewport is the resolved device of a scene. The page is Width x Height CSS pixels, and the
// video has DeviceScaleFactor device pixels for each CSS pixel.
type Viewport struct {
	Width             int
	Height            int
	DeviceScaleFactor float64
	IsMobile          bool
	HasTouch          bool
	UserAgent         string // empty keeps the user agent of Chrome
}

// DesktopViewport is the viewport of a scene that sets no device.
var DesktopViewport = Viewport{Width: 1920, Height: 1080, DeviceScaleFactor: 1}

// OrDesktop returns v, or DesktopViewport when v is the zero value.
func (v Viewport) OrDesktop() Viewport {
	if v == (Viewport{}) {
		return DesktopViewport
	}
	return v
}

// FrameSize returns the size of a captured frame in device pixels.
func (v Viewport) FrameSize() (int, int) {
	return int(float64(v.Width)*v.DeviceScaleFactor + 0.5), int(float64(v.Height)*v.DeviceScaleFactor + 0.5)
}

// VideoSize returns the size of the video: the frame size rounded down to even numbers, which
// H.264 with yuv420p needs.
func (v Viewport) VideoSize() (int, int) {
	w, h := v.FrameSize()
	return w &^ 1, h &^ 1
}

func (e Emulation) isZero() bool {
	return e == Emulation{}
}

// playwrightDevice is one entry of devices.json.
type playwrightDevice struct {
	UserAgent         string  `json:"userAgent"`
	Viewport          Size    `json:"viewport"`
	DeviceScaleFactor float64 `json:"deviceScaleFactor"`
	IsMobile          bool    `json:"isMobile"`
	HasTouch          bool    `json:"hasTouch"`
}

var devices = sync.OnceValue(func() map[string]playwrightDevice {
	var m map[string]playwrightDevice
	if err := json.Unmarshal(devicesJSON, &m); err != nil {
		panic(fmt.Sprintf("parse devices.json: %v", err))
	}
	return m
})

// Viewport resolves the device of the scene.
func (s *Scene) Viewport() (Viewport, error) {
	e := s.Emulation
	v := DesktopViewport
	if e.Device != "" {
		d, ok := devices()[e.Device]
		if !ok {
			return Viewport{}, fmt.Errorf("device: unknown device %q; use a Playwright device name%s", e.Device, deviceHint(e.Device))
		}
		v = Viewport{
			Width: d.Viewport.Width, Height: d.Viewport.Height, DeviceScaleFactor: d.DeviceScaleFactor,
			IsMobile: d.IsMobile, HasTouch: d.HasTouch, UserAgent: d.UserAgent,
		}
	}
	if e.Viewport != nil {
		v.Width, v.Height = e.Viewport.Width, e.Viewport.Height
	}
	if e.DeviceScaleFactor != nil {
		v.DeviceScaleFactor = *e.DeviceScaleFactor
	}
	if e.IsMobile != nil {
		v.IsMobile = *e.IsMobile
	}
	if e.HasTouch != nil {
		v.HasTouch = *e.HasTouch
	}
	if e.UserAgent != "" {
		v.UserAgent = e.UserAgent
	}
	if v.Width < 1 || v.Height < 1 || v.Width > 3840 || v.Height > 3840 {
		return Viewport{}, fmt.Errorf("viewport: width and height must be from 1 to 3840, got %dx%d", v.Width, v.Height)
	}
	if v.DeviceScaleFactor < 1 || v.DeviceScaleFactor > 5 {
		return Viewport{}, fmt.Errorf("deviceScaleFactor must be from 1 to 5, got %g", v.DeviceScaleFactor)
	}
	if w, h := v.FrameSize(); w > 8192 || h > 8192 {
		return Viewport{}, fmt.Errorf("viewport x deviceScaleFactor is %dx%d; the video can be at most 8192 pixels on a side", w, h)
	}
	return v, nil
}

// deviceHint names the Playwright devices whose names contain the first word of name.
func deviceHint(name string) string {
	word := strings.ToLower(strings.Fields(name + " x")[0])
	var names []string
	for n := range devices() {
		if strings.Contains(strings.ToLower(n), word) && !strings.HasSuffix(n, " landscape") {
			names = append(names, n)
		}
	}
	if len(names) == 0 {
		return ", such as \"iPhone 15\", \"Pixel 7\", or \"iPad Pro 11\""
	}
	slices.Sort(names)
	if len(names) > 8 {
		names = names[:8]
	}
	return ", such as \"" + strings.Join(names, "\", \"") + "\""
}

// validateTouch rejects the mouse actions that a touch screen does not have.
func (s *Scene) validateTouch() error {
	v, err := s.Viewport()
	if err != nil {
		return err
	}
	if !v.HasTouch {
		return nil
	}
	check := func(path string, actions []Action) error {
		return walkActions(path, actions, func(p string, a Action) error {
			switch {
			case a.Hover != nil, a.Move != nil, a.Wheel != nil:
				return fmt.Errorf("%s: hover, move, and wheel need a mouse, and the scene emulates a touch screen (hasTouch)", p)
			case a.Click != nil && (a.Click.Button != "" || len(a.Click.Modifiers) > 0),
				a.DblClick != nil && (a.DblClick.Button != "" || len(a.DblClick.Modifiers) > 0):
				return fmt.Errorf("%s: a tap has no button or modifiers, and the scene emulates a touch screen (hasTouch)", p)
			}
			return nil
		})
	}
	if err := check("setup", s.Setup); err != nil {
		return err
	}
	for i, b := range s.Beats {
		if err := check(fmt.Sprintf("beats[%d].do", i), b.Do); err != nil {
			return err
		}
	}
	return nil
}

func walkActions(path string, actions []Action, fn func(string, Action) error) error {
	for i, a := range actions {
		p := fmt.Sprintf("%s[%d]", path, i)
		if err := fn(p, a); err != nil {
			return err
		}
		if err := walkActions(p+".skip", a.Skip, fn); err != nil {
			return err
		}
	}
	return nil
}

var errEmulationTwice = errors.New("device, viewport, deviceScaleFactor, isMobile, hasTouch, and userAgent are set in more than one file")

func mergeEmulation(dst *Emulation, src Emulation) error {
	if src.isZero() {
		return nil
	}
	if !dst.isZero() {
		return errEmulationTwice
	}
	*dst = src
	return nil
}
