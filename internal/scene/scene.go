package scene

import (
	"fmt"
	"strings"
	"time"

	"gopkg.in/yaml.v3"
)

type Duration struct {
	time.Duration
}

func (d *Duration) UnmarshalYAML(value *yaml.Node) error {
	if value.Kind != yaml.ScalarNode || value.Tag != "!!str" {
		return fmt.Errorf("line %d: duration must be a string like \"500ms\" or \"2s\"", value.Line)
	}
	parsed, err := time.ParseDuration(value.Value)
	if err != nil {
		return fmt.Errorf("line %d: invalid duration %q: %w", value.Line, value.Value, err)
	}
	d.Duration = parsed
	return nil
}

type Theme struct {
	Accent     string `yaml:"accent,omitempty"`
	Background string `yaml:"background,omitempty"`
	Text       string `yaml:"text,omitempty"`
}

func DefaultTheme() Theme {
	return Theme{
		Accent:     "#3b82f6",
		Background: "#09090b",
		Text:       "#f8fafc",
	}
}

func (t Theme) IsZero() bool {
	return t.Accent == "" && t.Background == "" && t.Text == ""
}

func (t Theme) Trimmed() Theme {
	return Theme{
		Accent:     strings.TrimSpace(t.Accent),
		Background: strings.TrimSpace(t.Background),
		Text:       strings.TrimSpace(t.Text),
	}
}

func (t Theme) Merge(override Theme) Theme {
	out := t
	if override.Accent != "" {
		out.Accent = override.Accent
	}
	if override.Background != "" {
		out.Background = override.Background
	}
	if override.Text != "" {
		out.Text = override.Text
	}
	return out
}

const HUDOff = "off"

const DefaultHUD = "top"

var HUDPositions = []string{"top", "top-left", "top-right", "bottom", "bottom-left", "bottom-right"}

type Scene struct {
	Dir       string   `yaml:"-"`
	Title     string   `yaml:"title,omitempty"`
	URL       string   `yaml:"url,omitempty"`
	Voice     Voice    `yaml:"voice,omitempty"`
	Theme     Theme    `yaml:"theme,omitempty"`
	Video     Video    `yaml:"video,omitempty"`
	HUD       string   `yaml:"hud,omitempty"`
	Include   []string `yaml:"include,omitempty"`
	Hide      []string `yaml:"hide,omitempty"`
	Clock     *Clock   `yaml:"clock,omitempty"`
	Auth      *Auth    `yaml:"auth,omitempty"`
	Mock      []Mock   `yaml:"mock,omitempty"`
	Emulation `yaml:",inline"`
	Setup     []Action `yaml:"setup,omitempty"`
	Beats     []Beat   `yaml:"beats"`
}

type includeFile struct {
	Theme     Theme    `yaml:"theme,omitempty"`
	Video     Video    `yaml:"video,omitempty"`
	Include   []string `yaml:"include,omitempty"`
	Hide      []string `yaml:"hide,omitempty"`
	Clock     *Clock   `yaml:"clock,omitempty"`
	Auth      *Auth    `yaml:"auth,omitempty"`
	Mock      []Mock   `yaml:"mock,omitempty"`
	Emulation `yaml:",inline"`
	Setup     []Action `yaml:"setup,omitempty"`
	Beats     []Beat   `yaml:"beats,omitempty"`
}

type Clock struct {
	Start string `yaml:"start"`
}

type Auth struct {
	Headers      map[string]string `yaml:"headers,omitempty"`
	StorageState string            `yaml:"storageState,omitempty"`
}

type Voice struct {
	Provider string `yaml:"provider"`
	Voice    string `yaml:"voice,omitempty"`
	Model    string `yaml:"model,omitempty"`
	Style    string `yaml:"style,omitempty"`
	BaseURL  string `yaml:"baseUrl,omitempty"`
}

type Beat struct {
	Say      string    `yaml:"say,omitempty"`
	Chapter  string    `yaml:"chapter,omitempty"`
	Do       []Action  `yaml:"do,omitempty"`
	Camera   *Camera   `yaml:"camera,omitempty"`
	Callout  *Callout  `yaml:"callout,omitempty"`
	Card     *Card     `yaml:"card,omitempty"`
	Diff     *Diff     `yaml:"diff,omitempty"`
	Duration *Duration `yaml:"duration,omitempty"`
}

func (b Beat) IsSlide() bool {
	return b.Card != nil || b.Diff != nil
}

const (
	ZoomRamp        = 400 * time.Millisecond
	minOverlayHold  = 600 * time.Millisecond
	readWordsPerSec = 3.5
)

func (b Beat) OverlayHold() time.Duration {
	if b.Callout == nil && b.Camera == nil {
		return 0
	}
	hold := minOverlayHold
	if b.Camera != nil && b.Camera.Zoom != nil {
		hold += 2 * ZoomRamp
	}
	if b.Callout != nil {
		words := len(strings.Fields(b.Callout.Text))
		hold = max(hold, time.Duration(float64(words)/readWordsPerSec*float64(time.Second)))
	}
	return hold
}

type Action struct {
	Goto     string         `yaml:"goto,omitempty"`
	Back     *bool          `yaml:"back,omitempty"`
	Reload   *bool          `yaml:"reload,omitempty"`
	Click    *PointerAction `yaml:"click,omitempty"`
	DblClick *PointerAction `yaml:"dblclick,omitempty"`
	Hover    *PointerAction `yaml:"hover,omitempty"`
	Move     *MoveAction    `yaml:"move,omitempty"`
	Type     *TypeAction    `yaml:"type,omitempty"`
	Fill     *FillAction    `yaml:"fill,omitempty"`
	Check    *Locator       `yaml:"check,omitempty"`
	Uncheck  *Locator       `yaml:"uncheck,omitempty"`
	Key      string         `yaml:"key,omitempty"`
	Select   *SelectAction  `yaml:"select,omitempty"`
	Drag     *DragAction    `yaml:"drag,omitempty"`
	Scroll   *ScrollAction  `yaml:"scroll,omitempty"`
	Wheel    *WheelAction   `yaml:"wheel,omitempty"`
	Upload   *UploadAction  `yaml:"upload,omitempty"`
	Dialog   *DialogAction  `yaml:"dialog,omitempty"`
	Wait     *WaitAction    `yaml:"wait,omitempty"`
	Clock    *ClockAction   `yaml:"clock,omitempty"`
	Mock     *Mock          `yaml:"mock,omitempty"`
	Tab      *TabAction     `yaml:"tab,omitempty"`
	Pause    *Duration      `yaml:"pause,omitempty"`
	Expect   *ExpectAction  `yaml:"expect,omitempty"`
	Skip     []Action       `yaml:"skip,omitempty"`
	JS       string         `yaml:"js,omitempty"`
	HUD      *bool          `yaml:"hud,omitempty"`
}

type Locator struct {
	Role        string   `yaml:"role,omitempty"`
	Name        string   `yaml:"name,omitempty"`
	TestID      string   `yaml:"testid,omitempty"`
	Label       string   `yaml:"label,omitempty"`
	Placeholder string   `yaml:"placeholder,omitempty"`
	Title       string   `yaml:"title,omitempty"`
	Alt         string   `yaml:"alt,omitempty"`
	Text        string   `yaml:"text,omitempty"`
	CSS         string   `yaml:"css,omitempty"`
	XPath       string   `yaml:"xpath,omitempty"`
	HasText     string   `yaml:"hasText,omitempty"`
	Has         *Locator `yaml:"has,omitempty"`
	Frame       *Locator `yaml:"frame,omitempty"`
	Within      *Locator `yaml:"within,omitempty"`
	Nth         *int     `yaml:"nth,omitempty"`
	First       bool     `yaml:"first,omitempty"`
	Last        bool     `yaml:"last,omitempty"`
}

func (l Locator) HasAnchor() bool {
	return l.Role != "" || l.TestID != "" || l.Label != "" || l.Placeholder != "" || l.Title != "" ||
		l.Alt != "" || l.Text != "" || l.CSS != "" || l.XPath != ""
}

type PointerAction struct {
	Locator   `yaml:",inline"`
	Position  *Position `yaml:"position,omitempty"`
	Button    string    `yaml:"button,omitempty"`
	Modifiers []string  `yaml:"modifiers,omitempty"`
}

type Position struct {
	X  *float64 `yaml:"x,omitempty"`
	Y  *float64 `yaml:"y,omitempty"`
	RX *float64 `yaml:"rx,omitempty"`
	RY *float64 `yaml:"ry,omitempty"`
}

type MoveAction struct {
	X *float64 `yaml:"x,omitempty"`
	Y *float64 `yaml:"y,omitempty"`
}

type TypeAction struct {
	Into  Locator   `yaml:"into"`
	Text  string    `yaml:"text"`
	Clear bool      `yaml:"clear,omitempty"`
	Delay *Duration `yaml:"delay,omitempty"`
}

type FillAction struct {
	Into Locator `yaml:"into"`
	Text string  `yaml:"text"`
}

type SelectAction struct {
	In    Locator `yaml:"in"`
	Value string  `yaml:"value,omitempty"`
	Label string  `yaml:"label,omitempty"`
}

type DragAction struct {
	From     Locator   `yaml:"from"`
	Position *Position `yaml:"position,omitempty"`
	To       *Locator  `yaml:"to,omitempty"`
	DX       float64   `yaml:"dx,omitempty"`
	DY       float64   `yaml:"dy,omitempty"`
}

type ScrollAction struct {
	Target *Locator `yaml:"target,omitempty"`
	X      int      `yaml:"x,omitempty"`
	Y      int      `yaml:"y,omitempty"`
}

type WheelAction struct {
	Locator  `yaml:",inline"`
	Position *Position `yaml:"position,omitempty"`
	DX       float64   `yaml:"dx,omitempty"`
	DY       float64   `yaml:"dy,omitempty"`
}

type UploadAction struct {
	Into  Locator  `yaml:"into"`
	Files []string `yaml:"files"`
}

type DialogAction struct {
	Accept bool    `yaml:"accept,omitempty"`
	Text   *string `yaml:"text,omitempty"`
}

type WaitAction struct {
	Locator  `yaml:",inline"`
	URL      string    `yaml:"url,omitempty"`
	Hidden   bool      `yaml:"hidden,omitempty"`
	JS       string    `yaml:"js,omitempty"`
	Response string    `yaml:"response,omitempty"`
	Status   int       `yaml:"status,omitempty"`
	Timeout  *Duration `yaml:"timeout,omitempty"`
}

type ClockAction struct {
	Advance *Duration `yaml:"advance"`
}

type TabAction struct {
	URL   string `yaml:"url,omitempty"`
	Index int    `yaml:"index,omitempty"`
}

type ExpectAction struct {
	Locator `yaml:",inline"`
	URL     string  `yaml:"url,omitempty"`
	Hidden  bool    `yaml:"hidden,omitempty"`
	Value   *string `yaml:"value,omitempty"`
}

type Camera struct {
	Zoom      *Zoom    `yaml:"zoom,omitempty"`
	Highlight *Locator `yaml:"highlight,omitempty"`
	Dim       *Locator `yaml:"dim,omitempty"`
}

type Zoom struct {
	Locator `yaml:",inline"`
	Scale   float64 `yaml:"scale,omitempty"`
}

const DefaultZoomScale = 1.6

func (z Zoom) EffectiveScale() float64 {
	if z.Scale == 0 {
		return DefaultZoomScale
	}
	return z.Scale
}

type Callout struct {
	Text     string   `yaml:"text"`
	Target   *Locator `yaml:"target,omitempty"`
	Position string   `yaml:"position,omitempty"`
}

type Card struct {
	Kind     string `yaml:"kind"`
	Title    string `yaml:"title"`
	Subtitle string `yaml:"subtitle,omitempty"`
}

type Diff struct {
	Path  string `yaml:"path"`
	Base  string `yaml:"base"`
	Head  string `yaml:"head"`
	Title string `yaml:"title,omitempty"`
}
