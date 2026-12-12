package scene

import (
	"errors"
	"fmt"
	"net/url"
	"slices"
	"strings"
	"time"
)

var (
	validProviders = []string{"gemini", "elevenlabs", "openai", "say", "espeak"}
	validCardKinds = []string{"title", "section", "end"}
	validPositions = []string{"top", "bottom", "left", "right", "top-left", "top-right", "bottom-left", "bottom-right"}
)

// ValidateHexColor verifies that v is a strict #RRGGBB hex color.
func ValidateHexColor(v string) error {
	if len(v) != 7 || v[0] != '#' {
		return fmt.Errorf("invalid hex color %q (expected #RRGGBB)", v)
	}
	for i := 1; i < 7; i++ {
		c := v[i]
		if (c < '0' || c > '9') && (c < 'a' || c > 'f') && (c < 'A' || c > 'F') {
			return fmt.Errorf("invalid hex color %q (expected #RRGGBB)", v)
		}
	}
	return nil
}

// Validate checks that any non-empty Theme colors are valid #RRGGBB hex values.
func (t Theme) Validate() error {
	for _, pair := range []struct {
		field string
		val   string
	}{
		{"accent", t.Accent},
		{"background", t.Background},
		{"text", t.Text},
	} {
		if pair.val == "" {
			continue
		}
		if err := ValidateHexColor(pair.val); err != nil {
			return fmt.Errorf("theme.%s: %w", pair.field, err)
		}
	}
	return nil
}

// Validate checks every scene field before browser launch or TTS synthesis.
func (s *Scene) Validate() error {
	if len(s.Beats) == 0 {
		return errors.New("beats must not be empty")
	}

	needsBrowser := len(s.Setup) > 0
	needsVoice := false
	for _, b := range s.Beats {
		if !b.IsSlide() {
			needsBrowser = true
		}
		if strings.TrimSpace(b.Say) != "" {
			needsVoice = true
		}
	}

	if s.URL != "" {
		if err := validateBaseURL(s.URL, []string{"http", "https", "file"}); err != nil {
			return fmt.Errorf("url: %w", err)
		}
	} else if needsBrowser {
		return errors.New("url is required when scene has setup or browser beats")
	}

	if err := validateVoice(s.Voice, needsVoice); err != nil {
		return fmt.Errorf("voice: %w", err)
	}
	if err := s.Theme.Validate(); err != nil {
		return err
	}
	if err := validateHUD(s.HUD); err != nil {
		return err
	}
	if err := s.validateClock(); err != nil {
		return err
	}
	if err := s.validateAuth(); err != nil {
		return err
	}
	if err := s.validateTouch(); err != nil {
		return err
	}

	for i, sel := range s.Hide {
		if strings.TrimSpace(sel) == "" {
			return fmt.Errorf("hide[%d]: selector must not be empty", i)
		}
	}

	for i, a := range s.Setup {
		if err := validateAction(a, false); err != nil {
			return fmt.Errorf("setup[%d]: %w", i, err)
		}
	}

	for i, b := range s.Beats {
		if err := validateBeat(b); err != nil {
			return fmt.Errorf("beats[%d]: %w", i, err)
		}
	}
	return nil
}

func validateBaseURL(raw string, schemes []string) error {
	u, err := url.Parse(raw)
	if err != nil {
		return err
	}
	if !slices.Contains(schemes, u.Scheme) {
		return fmt.Errorf("unsupported scheme %q (expected %s)", u.Scheme, strings.Join(schemes, ", "))
	}
	if u.Scheme != "file" && u.Host == "" {
		return fmt.Errorf("missing host in %q", raw)
	}
	if u.Scheme == "file" && u.Path == "" {
		return fmt.Errorf("missing path in %q", raw)
	}
	return nil
}

func validateVoice(v Voice, required bool) error {
	if v.Provider == "" {
		if required {
			return errors.New("provider is required when beats contain say")
		}
		if v.Voice != "" || v.Model != "" || v.Style != "" || v.BaseURL != "" {
			return errors.New("provider is required when other voice fields are set")
		}
		return nil
	}
	if !slices.Contains(validProviders, v.Provider) {
		return fmt.Errorf("unknown provider %q (valid: %s)", v.Provider, strings.Join(validProviders, ", "))
	}
	if v.BaseURL != "" {
		if v.Provider != "openai" {
			return fmt.Errorf("baseUrl is only supported for openai provider, not %q", v.Provider)
		}
		if err := validateBaseURL(v.BaseURL, []string{"http", "https"}); err != nil {
			return fmt.Errorf("baseUrl: %w", err)
		}
	}
	if required && v.Provider != "say" && v.Provider != "espeak" && strings.TrimSpace(v.Voice) == "" {
		return fmt.Errorf("voice is required for provider %q", v.Provider)
	}
	return nil
}

func validateBeat(b Beat) error {
	if b.Card != nil && b.Diff != nil {
		return errors.New("beat cannot specify both card and diff")
	}
	if b.Duration != nil && b.Duration.Duration <= 0 {
		return errors.New("duration must be positive")
	}
	if err := validateBeatSlide(b); err != nil {
		return err
	}
	if strings.TrimSpace(b.Say) == "" && len(b.Do) == 0 && b.Duration == nil {
		return errors.New("silent beat without actions must specify duration")
	}
	for i, a := range b.Do {
		if err := validateAction(a, true); err != nil {
			return fmt.Errorf("do[%d]: %w", i, err)
		}
	}
	if b.Camera != nil {
		if err := validateCamera(*b.Camera); err != nil {
			return fmt.Errorf("camera: %w", err)
		}
	}
	if b.Callout != nil {
		if err := validateCallout(*b.Callout); err != nil {
			return fmt.Errorf("callout: %w", err)
		}
	}
	return nil
}

func validateBeatSlide(b Beat) error {
	if b.Card != nil {
		if len(b.Do) > 0 || b.Camera != nil || b.Callout != nil {
			return errors.New("card beat cannot have do, camera, or callout")
		}
		if !slices.Contains(validCardKinds, b.Card.Kind) {
			return fmt.Errorf("card.kind %q must be one of: %s", b.Card.Kind, strings.Join(validCardKinds, ", "))
		}
		if strings.TrimSpace(b.Card.Title) == "" {
			return errors.New("card.title must not be empty")
		}
	}
	if b.Diff != nil {
		if len(b.Do) > 0 || b.Camera != nil || b.Callout != nil {
			return errors.New("diff beat cannot have do, camera, or callout")
		}
		if strings.TrimSpace(b.Diff.Path) == "" {
			return errors.New("diff.path must not be empty")
		}
		if strings.TrimSpace(b.Diff.Base) == "" {
			return errors.New("diff.base must not be empty")
		}
		if strings.TrimSpace(b.Diff.Head) == "" {
			return errors.New("diff.head must not be empty")
		}
	}
	return nil
}

func validateCamera(c Camera) error {
	if c.Zoom == nil && c.Highlight == nil && c.Dim == nil {
		return errors.New("camera must specify at least one of zoom, highlight, or dim")
	}
	if c.Zoom != nil {
		if err := validateLocator(c.Zoom.Locator); err != nil {
			return fmt.Errorf("zoom: %w", err)
		}
		if c.Zoom.Scale != 0 && c.Zoom.Scale <= 1.0 {
			return fmt.Errorf("zoom.scale must be > 1.0 (got %v)", c.Zoom.Scale)
		}
	}
	if c.Highlight != nil {
		if err := validateLocator(*c.Highlight); err != nil {
			return fmt.Errorf("highlight: %w", err)
		}
	}
	if c.Dim != nil {
		if err := validateLocator(*c.Dim); err != nil {
			return fmt.Errorf("dim: %w", err)
		}
	}
	return nil
}

func validateCallout(c Callout) error {
	if strings.TrimSpace(c.Text) == "" {
		return errors.New("text must not be empty")
	}
	if c.Target != nil {
		if err := validateLocator(*c.Target); err != nil {
			return fmt.Errorf("target: %w", err)
		}
	}
	if c.Position != "" && !slices.Contains(validPositions, c.Position) {
		return fmt.Errorf("position %q must be one of: %s", c.Position, strings.Join(validPositions, ", "))
	}
	return nil
}

func actionOperations(a Action) []string {
	type opCheck struct {
		name string
		set  bool
	}
	checks := []opCheck{
		{"goto", a.Goto != ""},
		{"back", a.Back != nil},
		{"reload", a.Reload != nil},
		{"click", a.Click != nil},
		{"dblclick", a.DblClick != nil},
		{"hover", a.Hover != nil},
		{"move", a.Move != nil},
		{"type", a.Type != nil},
		{"fill", a.Fill != nil},
		{"check", a.Check != nil},
		{"uncheck", a.Uncheck != nil},
		{"key", a.Key != ""},
		{"select", a.Select != nil},
		{"drag", a.Drag != nil},
		{"scroll", a.Scroll != nil},
		{"wheel", a.Wheel != nil},
		{"upload", a.Upload != nil},
		{"dialog", a.Dialog != nil},
		{"wait", a.Wait != nil},
		{"clock", a.Clock != nil},
		{"tab", a.Tab != nil},
		{"pause", a.Pause != nil},
		{"expect", a.Expect != nil},
		{"skip", a.Skip != nil},
		{"js", a.JS != ""},
	}
	var set []string
	for _, c := range checks {
		if c.set {
			set = append(set, c.name)
		}
	}
	return set
}

func validateHUD(hud string) error {
	if hud != "" && hud != HUDOff && !slices.Contains(HUDPositions, hud) {
		return fmt.Errorf("hud: unknown position %q (use %s, or %s)", hud, strings.Join(HUDPositions, ", "), HUDOff)
	}
	return nil
}

func validateActionHUD(op string, hud *bool) error {
	if hud == nil {
		return nil
	}
	if *hud {
		return errors.New("hud must be false")
	}
	if op != "key" && op != "click" && op != "dblclick" {
		return fmt.Errorf("hud applies to key, click, and dblclick, not %s", op)
	}
	return nil
}

func validateAction(a Action, allowSkip bool) error {
	set := actionOperations(a)
	if len(set) == 0 {
		return errors.New("action has no operation set")
	}
	if len(set) > 1 {
		return fmt.Errorf("action must specify exactly one operation, got: %s", strings.Join(set, ", "))
	}
	if err := validateActionHUD(set[0], a.HUD); err != nil {
		return err
	}

	switch set[0] {
	case "goto", "back", "reload", "key", "pause", "js", "skip":
		return validateControlAction(set[0], a, allowSkip)
	case "click", "dblclick", "hover", "move", "type", "fill", "check", "uncheck", "select", "drag", "scroll", "wheel", "upload":
		return validateInputAction(set[0], a)
	case "wait":
		return validateWaitAction(*a.Wait)
	case "clock":
		if a.Clock.Advance == nil || a.Clock.Advance.Duration <= 0 {
			return errors.New("clock.advance must be positive")
		}
		return nil
	case "tab":
		return validateTabAction(*a.Tab)
	case "expect":
		return validateExpectAction(*a.Expect)
	case "dialog":
		if a.Dialog.Text != nil && !a.Dialog.Accept {
			return errors.New("dialog.text needs accept: true")
		}
		return nil
	default:
		return fmt.Errorf("unsupported action %q", set[0])
	}
}

func validateControlAction(op string, a Action, allowSkip bool) error {
	switch op {
	case "goto":
		if strings.TrimSpace(a.Goto) == "" {
			return errors.New("goto must not be empty")
		}
	case "back":
		if !*a.Back {
			return errors.New("back must be true")
		}
	case "reload":
		if !*a.Reload {
			return errors.New("reload must be true")
		}
	case "key":
		if _, err := ParseKeyChord(a.Key); err != nil {
			return err
		}
	case "pause":
		if a.Pause.Duration <= 0 {
			return errors.New("pause must be positive")
		}
	case "js":
		if strings.TrimSpace(a.JS) == "" {
			return errors.New("js must not be empty")
		}
	case "skip":
		if !allowSkip {
			return errors.New("skip is not allowed here")
		}
		if len(a.Skip) == 0 {
			return errors.New("skip must contain at least one action")
		}
		for i, sub := range a.Skip {
			if err := validateAction(sub, false); err != nil {
				return fmt.Errorf("skip[%d]: %w", i, err)
			}
		}
	}
	return nil
}

func validateInputAction(op string, a Action) error {
	switch op {
	case "click":
		return prefixErr("click", validatePointerAction(*a.Click, true))
	case "dblclick":
		return prefixErr("dblclick", validatePointerAction(*a.DblClick, true))
	case "hover":
		return prefixErr("hover", validatePointerAction(*a.Hover, false))
	case "fill":
		return prefixErr("fill.into", validateLocator(a.Fill.Into))
	case "check":
		return prefixErr("check", validateLocator(*a.Check))
	case "uncheck":
		return prefixErr("uncheck", validateLocator(*a.Uncheck))
	case "move":
		return validateMoveAction(*a.Move)
	case "type":
		return validateTypeAction(*a.Type)
	case "select":
		if err := validateLocator(a.Select.In); err != nil {
			return fmt.Errorf("select.in: %w", err)
		}
		if (a.Select.Value == "") == (a.Select.Label == "") {
			return errors.New("select: specify exactly one of value or label")
		}
	case "drag":
		return validateDragAction(*a.Drag)
	case "scroll":
		if a.Scroll.Target != nil {
			return prefixErr("scroll.target", validateLocator(*a.Scroll.Target))
		}
		if a.Scroll.X == 0 && a.Scroll.Y == 0 {
			return errors.New("scroll: specify target or non-zero x/y")
		}
	case "wheel":
		return validateWheelAction(*a.Wheel)
	case "upload":
		return validateUploadAction(*a.Upload)
	}
	return nil
}

func validateMoveAction(m MoveAction) error {
	if m.X == nil || m.Y == nil {
		return errors.New("move: specify both x and y (to point at an element, use hover)")
	}
	return nil
}

func validatePointerAction(p PointerAction, click bool) error {
	if err := validateLocator(p.Locator); err != nil {
		return err
	}
	if err := validatePosition(p.Position); err != nil {
		return err
	}
	if !click && (p.Button != "" || len(p.Modifiers) > 0) {
		return errors.New("button and modifiers apply to click and dblclick only")
	}
	if _, err := ParseButton(p.Button); err != nil {
		return err
	}
	_, _, err := ParseModifiers(p.Modifiers)
	return err
}

func validatePosition(p *Position) error {
	switch {
	case p == nil:
		return nil
	case p.X != nil && p.Y != nil && p.RX == nil && p.RY == nil:
		if *p.X < 0 || *p.Y < 0 {
			return errors.New("position: x and y must be >= 0")
		}
	case p.RX != nil && p.RY != nil && p.X == nil && p.Y == nil:
		if *p.RX < 0 || *p.RX >= 1 || *p.RY < 0 || *p.RY >= 1 {
			return errors.New("position: rx and ry must be >= 0 and < 1")
		}
	default:
		return errors.New("position: set either x and y, or rx and ry")
	}
	return nil
}

func validateDragAction(d DragAction) error {
	if err := validateLocator(d.From); err != nil {
		return fmt.Errorf("drag.from: %w", err)
	}
	if err := validatePosition(d.Position); err != nil {
		return fmt.Errorf("drag: %w", err)
	}
	byOffset := d.DX != 0 || d.DY != 0
	if (d.To != nil) == byOffset {
		return errors.New("drag: specify either to or dx/dy")
	}
	if d.To != nil {
		return prefixErr("drag.to", validateLocator(*d.To))
	}
	return nil
}

func validateWheelAction(w WheelAction) error {
	if w.DX == 0 && w.DY == 0 {
		return errors.New("wheel: specify non-zero dx or dy")
	}
	if w.HasAnchor() {
		if err := validateLocator(w.Locator); err != nil {
			return fmt.Errorf("wheel: %w", err)
		}
		return prefixErr("wheel", validatePosition(w.Position))
	}
	if hasLocatorModifiers(w.Locator) || w.Position != nil {
		return errors.New("wheel: locator modifiers and position require a locator anchor")
	}
	return nil
}

func validateTypeAction(t TypeAction) error {
	if err := validateLocator(t.Into); err != nil {
		return fmt.Errorf("type.into: %w", err)
	}
	if t.Text == "" && !t.Clear {
		return errors.New("type.text must not be empty unless clear is true")
	}
	if t.Delay != nil && t.Delay.Duration <= 0 {
		return errors.New("type.delay must be positive")
	}
	return nil
}

func validateUploadAction(u UploadAction) error {
	if err := validateLocator(u.Into); err != nil {
		return fmt.Errorf("upload.into: %w", err)
	}
	if len(u.Files) == 0 {
		return errors.New("upload.files must not be empty")
	}
	for i, f := range u.Files {
		if strings.TrimSpace(f) == "" {
			return fmt.Errorf("upload.files[%d] must not be empty", i)
		}
	}
	return nil
}

func validateWaitAction(w WaitAction) error {
	if w.Timeout != nil && w.Timeout.Duration <= 0 {
		return errors.New("wait.timeout must be positive")
	}
	if w.Status != 0 && w.Response == "" {
		return errors.New("wait.status needs wait.response")
	}
	if w.JS != "" || w.Response != "" {
		return validateWaitJSOrResponse(w)
	}
	if !w.HasAnchor() && w.URL == "" {
		return errors.New("wait: specify a locator, url, js, or response")
	}
	if w.HasAnchor() {
		if err := validateLocator(w.Locator); err != nil {
			return fmt.Errorf("wait: %w", err)
		}
		if w.Hidden && w.picksOne() {
			return errors.New("wait: hidden counts every match; remove nth, first, and last")
		}
	} else if hasLocatorModifiers(w.Locator) || w.Hidden {
		return errors.New("wait: locator modifiers and hidden require a locator anchor")
	}
	if w.Timeout != nil && w.Timeout.Duration <= 0 {
		return errors.New("wait.timeout must be positive")
	}
	return nil
}

func validateExpectAction(e ExpectAction) error {
	if !e.HasAnchor() && e.URL == "" {
		return errors.New("expect: specify a locator or url")
	}
	if e.HasAnchor() {
		if err := validateLocator(e.Locator); err != nil {
			return fmt.Errorf("expect: %w", err)
		}
		if e.Hidden && e.picksOne() {
			return errors.New("expect: hidden counts every match; remove nth, first, and last")
		}
	} else if hasLocatorModifiers(e.Locator) || e.Hidden {
		return errors.New("expect: locator modifiers and hidden require a locator anchor")
	}
	if e.Hidden && e.Value != nil {
		return errors.New("expect: hidden and value cannot both be set")
	}
	if e.Value != nil && !e.HasAnchor() {
		return errors.New("expect.value requires a locator")
	}
	return nil
}

// picksOne reports whether l selects one of several matches by position.
func (l Locator) picksOne() bool {
	return l.Nth != nil || l.First || l.Last
}

func hasLocatorModifiers(l Locator) bool {
	return l.Name != "" || l.Nth != nil || l.First || l.Last || l.Within != nil || l.Frame != nil ||
		l.HasText != "" || l.Has != nil
}

func validateLocator(l Locator) error {
	if !l.HasAnchor() {
		return errors.New("locator must specify at least one of role, testid, label, placeholder, title, alt, text, css, or xpath")
	}
	if l.Name != "" && l.Role == "" {
		return errors.New("locator name requires role")
	}
	if l.XPath != "" && l.Role != "" {
		return errors.New("locator xpath cannot be combined with role")
	}
	if l.Nth != nil && *l.Nth < 1 {
		return fmt.Errorf("locator nth must be >= 1 (got %d)", *l.Nth)
	}
	if (l.Nth != nil && (l.First || l.Last)) || (l.First && l.Last) {
		return errors.New("locator may set only one of nth, first, and last")
	}
	if l.Has != nil && l.Has.picksOne() {
		return errors.New("has: nth, first, and last do not apply; has keeps elements that contain any match")
	}
	for _, sub := range []struct {
		name string
		loc  *Locator
	}{{"within", l.Within}, {"frame", l.Frame}, {"has", l.Has}} {
		if sub.loc == nil {
			continue
		}
		if err := validateLocator(*sub.loc); err != nil {
			return fmt.Errorf("%s: %w", sub.name, err)
		}
	}
	return nil
}

func prefixErr(prefix string, err error) error {
	if err == nil {
		return nil
	}
	return fmt.Errorf("%s: %w", prefix, err)
}

func validateTabAction(t TabAction) error {
	if (t.URL == "") == (t.Index == 0) {
		return errors.New("tab: specify either url or index")
	}
	if t.Index < 0 {
		return errors.New("tab.index starts at 1")
	}
	return nil
}

// StartTime returns the start time of the scene clock.
func (c Clock) StartTime() (time.Time, error) {
	t, err := time.Parse(time.RFC3339, c.Start)
	if err != nil {
		return time.Time{}, fmt.Errorf("clock.start must be an RFC 3339 time such as 2026-06-01T10:00:00Z: %w", err)
	}
	return t, nil
}

func (s *Scene) validateClock() error {
	if s.Clock == nil {
		for _, actions := range s.actionLists() {
			if usesClock(actions) {
				return errors.New("clock action needs a scene clock: add clock: {start: ...} to the scene")
			}
		}
		return nil
	}
	_, err := s.Clock.StartTime()
	return err
}

func (s *Scene) validateAuth() error {
	if s.Auth == nil {
		return nil
	}
	if len(s.Auth.Headers) == 0 && s.Auth.StorageState == "" {
		return errors.New("auth: specify headers or storageState")
	}
	if len(s.Auth.Headers) > 0 {
		if !strings.HasPrefix(s.URL, "http://") && !strings.HasPrefix(s.URL, "https://") {
			return errors.New("auth.headers needs an http or https scene url: reel sends the headers to its origin only")
		}
		for name := range s.Auth.Headers {
			if name == "" || strings.ContainsAny(name, " \t:") {
				return fmt.Errorf("auth.headers: invalid header name %q", name)
			}
		}
	}
	return nil
}

// actionLists returns the setup and the do list of each beat.
func (s *Scene) actionLists() [][]Action {
	lists := [][]Action{s.Setup}
	for _, b := range s.Beats {
		lists = append(lists, b.Do)
	}
	return lists
}

func usesClock(actions []Action) bool {
	for _, a := range actions {
		if a.Clock != nil || usesClock(a.Skip) {
			return true
		}
	}
	return false
}

func validateWaitJSOrResponse(w WaitAction) error {
	if (w.JS != "" && w.Response != "") || w.HasAnchor() || hasLocatorModifiers(w.Locator) || w.URL != "" || w.Hidden {
		return errors.New("wait: js and response each go alone; do not combine them with a locator, url, or each other")
	}
	if w.Status != 0 && (w.Status < 100 || w.Status > 599) {
		return errors.New("wait.status must be an HTTP status from 100 to 599")
	}
	return nil
}
