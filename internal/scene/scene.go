package scene

import (
	"fmt"
	"strings"
	"time"

	"gopkg.in/yaml.v3"
)

// Duration parses Go duration strings such as "500ms" or "2.5s" from YAML.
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

// Theme controls the visual palette for cards, diff slides, overlays, callouts, and key HUD.
type Theme struct {
	Accent     string `yaml:"accent,omitempty"`
	Background string `yaml:"background,omitempty"`
	Text       string `yaml:"text,omitempty"`
}

// DefaultTheme returns the default Obsidian + Electric Blue theme.
func DefaultTheme() Theme {
	return Theme{
		Accent:     "#3b82f6",
		Background: "#09090b",
		Text:       "#f8fafc",
	}
}

// IsZero reports whether all theme fields are unset.
func (t Theme) IsZero() bool {
	return t.Accent == "" && t.Background == "" && t.Text == ""
}

// Trimmed returns a copy of t with whitespace removed from every field.
func (t Theme) Trimmed() Theme {
	return Theme{
		Accent:     strings.TrimSpace(t.Accent),
		Background: strings.TrimSpace(t.Background),
		Text:       strings.TrimSpace(t.Text),
	}
}

// Merge returns t overlaid with any non-empty fields from override.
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

// HUDOff turns the key HUD off for the whole scene.
const HUDOff = "off"

// DefaultHUD is the place of the key HUD when the scene does not set hud. It keeps the HUD
// clear of the subtitles, which a player wraps across the whole width at the bottom.
const DefaultHUD = "top"

// HUDPositions are the places of the key HUD on the screen.
var HUDPositions = []string{"top", "top-left", "top-right", "bottom", "bottom-left", "bottom-right"}

// Scene is the top-level YAML specification for a reel walkthrough.
type Scene struct {
	Dir       string   `yaml:"-"`
	Title     string   `yaml:"title,omitempty"`
	URL       string   `yaml:"url,omitempty"`
	Voice     Voice    `yaml:"voice,omitempty"`
	Theme     Theme    `yaml:"theme,omitempty"`
	HUD       string   `yaml:"hud,omitempty"` // one of HUDPositions or HUDOff; empty means DefaultHUD
	Include   []string `yaml:"include,omitempty"`
	Hide      []string `yaml:"hide,omitempty"`
	Clock     *Clock   `yaml:"clock,omitempty"`
	Auth      *Auth    `yaml:"auth,omitempty"`
	Emulation `yaml:",inline"`
	Setup     []Action `yaml:"setup,omitempty"`
	Beats     []Beat   `yaml:"beats"`
}

// includeFile is the allowed YAML subset for files referenced by include.
type includeFile struct {
	Theme     Theme    `yaml:"theme,omitempty"`
	Include   []string `yaml:"include,omitempty"`
	Hide      []string `yaml:"hide,omitempty"`
	Clock     *Clock   `yaml:"clock,omitempty"`
	Auth      *Auth    `yaml:"auth,omitempty"`
	Emulation `yaml:",inline"`
	Setup     []Action `yaml:"setup,omitempty"`
	Beats     []Beat   `yaml:"beats,omitempty"`
}

// Clock sets the time of the page clock (Date, timers, performance.now) at the first navigation.
// From there the clock runs at normal speed; a clock action moves it forward.
type Clock struct {
	Start string `yaml:"start"` // RFC 3339, such as 2026-06-01T10:00:00Z
}

// Auth sets the browser auth state before the first navigation.
type Auth struct {
	// Headers go on every request to the origin of the scene url. A value can use ${VAR}
	// from the environment or .env.
	Headers map[string]string `yaml:"headers,omitempty"`
	// StorageState is a Playwright storage state file: cookies and the localStorage of origins.
	StorageState string `yaml:"storageState,omitempty"`
}

// Voice configures the TTS provider for the scene.
type Voice struct {
	Provider string `yaml:"provider"`
	Voice    string `yaml:"voice,omitempty"`
	Model    string `yaml:"model,omitempty"`
	Style    string `yaml:"style,omitempty"`
	BaseURL  string `yaml:"baseUrl,omitempty"`
}

// Beat pairs a narration line (or explicit duration) with actions, camera, or slides.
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

// IsSlide reports whether the beat renders a standalone card or diff instead of browser capture.
func (b Beat) IsSlide() bool {
	return b.Card != nil || b.Diff != nil
}

// Action represents a single browser action. Exactly one field must be set.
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
	Tab      *TabAction     `yaml:"tab,omitempty"`
	Pause    *Duration      `yaml:"pause,omitempty"`
	Expect   *ExpectAction  `yaml:"expect,omitempty"`
	Skip     []Action       `yaml:"skip,omitempty"`
	JS       string         `yaml:"js,omitempty"`
	HUD      *bool          `yaml:"hud,omitempty"` // false hides the key HUD for this key, click, or dblclick
}

// Locator identifies exactly one visible element on the page. A text value written as
// /pattern/flags is a JavaScript regular expression; any other value matches exactly after
// whitespace normalization.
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

// HasAnchor reports whether any primary locator anchor is set.
func (l Locator) HasAnchor() bool {
	return l.Role != "" || l.TestID != "" || l.Label != "" || l.Placeholder != "" || l.Title != "" ||
		l.Alt != "" || l.Text != "" || l.CSS != "" || l.XPath != ""
}

// PointerAction points the cursor at an element for click, dblclick, or hover. Position
// picks the point inside the element (the center by default). Button and Modifiers apply to
// click and dblclick.
type PointerAction struct {
	Locator   `yaml:",inline"`
	Position  *Position `yaml:"position,omitempty"`
	Button    string    `yaml:"button,omitempty"`
	Modifiers []string  `yaml:"modifiers,omitempty"`
}

// Position is a point inside an element, measured from its top-left corner: X and Y in pixels of
// the element box as drawn, or RX and RY as fractions of its width and height (0 <= r < 1).
// Set one pair.
type Position struct {
	X  *float64 `yaml:"x,omitempty"`
	Y  *float64 `yaml:"y,omitempty"`
	RX *float64 `yaml:"rx,omitempty"`
	RY *float64 `yaml:"ry,omitempty"`
}

// MoveAction moves the cursor to viewport coordinates.
type MoveAction struct {
	X *float64 `yaml:"x,omitempty"`
	Y *float64 `yaml:"y,omitempty"`
}

// TypeAction clicks/focuses an element and types text into it.
type TypeAction struct {
	Into  Locator   `yaml:"into"`
	Text  string    `yaml:"text"`
	Clear bool      `yaml:"clear,omitempty"`
	Delay *Duration `yaml:"delay,omitempty"`
}

// FillAction replaces the value of an input, a textarea, or a contenteditable element with
// Text at once. For a range, date, time, datetime-local, color, month, or week input, Text is
// the value.
type FillAction struct {
	Into Locator `yaml:"into"`
	Text string  `yaml:"text"`
}

// SelectAction selects an option in a <select> element by value or visible label.
type SelectAction struct {
	In    Locator `yaml:"in"`
	Value string  `yaml:"value,omitempty"`
	Label string  `yaml:"label,omitempty"`
}

// DragAction presses the mouse on From (at Position, or its center), moves to the center of
// To or by DX and DY pixels, and releases. Chrome starts a native HTML5 drag on its own when
// From is draggable.
type DragAction struct {
	From     Locator   `yaml:"from"`
	Position *Position `yaml:"position,omitempty"`
	To       *Locator  `yaml:"to,omitempty"`
	DX       float64   `yaml:"dx,omitempty"`
	DY       float64   `yaml:"dy,omitempty"`
}

// ScrollAction scrolls the page or a specific element.
type ScrollAction struct {
	Target *Locator `yaml:"target,omitempty"`
	X      int      `yaml:"x,omitempty"`
	Y      int      `yaml:"y,omitempty"`
}

// WheelAction turns the mouse wheel by DX and DY pixels over an element (at Position, or its
// center), or at the cursor when no locator is set.
type WheelAction struct {
	Locator  `yaml:",inline"`
	Position *Position `yaml:"position,omitempty"`
	DX       float64   `yaml:"dx,omitempty"`
	DY       float64   `yaml:"dy,omitempty"`
}

// UploadAction attaches files to an <input type="file"> element.
type UploadAction struct {
	Into  Locator  `yaml:"into"`
	Files []string `yaml:"files"`
}

// DialogAction accepts or dismisses the next native JavaScript dialog (alert, confirm,
// prompt) of the same beat or setup. Text is the answer to a prompt and needs Accept.
type DialogAction struct {
	Accept bool    `yaml:"accept,omitempty"`
	Text   *string `yaml:"text,omitempty"`
}

// WaitAction waits for an element (inline Locator), a URL match, a truthy JavaScript expression,
// or a network response. Response matches responses that arrive after the previous action
// started, so a fast response to that action is not missed.
type WaitAction struct {
	Locator  `yaml:",inline"`
	URL      string    `yaml:"url,omitempty"`
	Hidden   bool      `yaml:"hidden,omitempty"`
	JS       string    `yaml:"js,omitempty"`
	Response string    `yaml:"response,omitempty"`
	Status   int       `yaml:"status,omitempty"`
	Timeout  *Duration `yaml:"timeout,omitempty"`
}

// ClockAction moves the page clock forward by Advance and runs the timers that come due, in order.
type ClockAction struct {
	Advance *Duration `yaml:"advance"`
}

// TabAction makes another tab of the scene the active one: the first tab whose URL matches URL,
// or the tab at Index (1 is the first tab, then tabs in the order they opened).
type TabAction struct {
	URL   string `yaml:"url,omitempty"`
	Index int    `yaml:"index,omitempty"`
}

// ExpectAction asserts an element state or URL match.
type ExpectAction struct {
	Locator `yaml:",inline"`
	URL     string  `yaml:"url,omitempty"`
	Hidden  bool    `yaml:"hidden,omitempty"`
	Value   *string `yaml:"value,omitempty"`
}

// Camera specifies render-time visual focus effects for a beat.
type Camera struct {
	Zoom      *Zoom    `yaml:"zoom,omitempty"`
	Highlight *Locator `yaml:"highlight,omitempty"`
	Dim       *Locator `yaml:"dim,omitempty"`
}

// Zoom crops and scales toward a located element during render.
type Zoom struct {
	Locator `yaml:",inline"`
	Scale   float64 `yaml:"scale,omitempty"`
}

// Callout renders a text annotation overlay on a beat.
type Callout struct {
	Text     string   `yaml:"text"`
	Target   *Locator `yaml:"target,omitempty"`
	Position string   `yaml:"position,omitempty"`
}

// Card renders a full-frame title, section, or end slide.
type Card struct {
	Kind     string `yaml:"kind"`
	Title    string `yaml:"title"`
	Subtitle string `yaml:"subtitle,omitempty"`
}

// Diff renders a before/after code diff slide from git refs.
type Diff struct {
	Path  string `yaml:"path"`
	Base  string `yaml:"base"`
	Head  string `yaml:"head"`
	Title string `yaml:"title,omitempty"`
}
