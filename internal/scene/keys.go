package scene

import (
	"fmt"
	"slices"
	"strings"
	"unicode"
)

// KeyChord is a parsed key action: the DOM key, code, Windows key code and text of the
// main key, the CDP modifier bits, and the label the on-screen key HUD shows.
type KeyChord struct {
	Key       string
	Code      string
	VK        int64
	Text      string
	Modifiers int64
	HUD       string
}

var keyModifiers = map[string]struct {
	bit int64
	hud string
}{
	"alt":     {1, "⌥"},
	"option":  {1, "⌥"},
	"opt":     {1, "⌥"},
	"ctrl":    {2, "⌃"},
	"control": {2, "⌃"},
	"cmd":     {4, "⌘"},
	"command": {4, "⌘"},
	"meta":    {4, "⌘"},
	"shift":   {8, "⇧"},
}

var namedKeys = map[string]KeyChord{
	"enter":      {Key: "Enter", Code: "Enter", VK: 13, Text: "\r", HUD: "↵ Enter"},
	"return":     {Key: "Enter", Code: "Enter", VK: 13, Text: "\r", HUD: "↵ Enter"},
	"escape":     {Key: "Escape", Code: "Escape", VK: 27, HUD: "Esc"},
	"esc":        {Key: "Escape", Code: "Escape", VK: 27, HUD: "Esc"},
	"tab":        {Key: "Tab", Code: "Tab", VK: 9, HUD: "⇥ Tab"},
	"backspace":  {Key: "Backspace", Code: "Backspace", VK: 8, HUD: "⌫"},
	"delete":     {Key: "Delete", Code: "Delete", VK: 46, HUD: "⌦"},
	"space":      {Key: " ", Code: "Space", VK: 32, Text: " ", HUD: "Space"},
	" ":          {Key: " ", Code: "Space", VK: 32, Text: " ", HUD: "Space"},
	"arrowup":    {Key: "ArrowUp", Code: "ArrowUp", VK: 38, HUD: "↑"},
	"up":         {Key: "ArrowUp", Code: "ArrowUp", VK: 38, HUD: "↑"},
	"arrowdown":  {Key: "ArrowDown", Code: "ArrowDown", VK: 40, HUD: "↓"},
	"down":       {Key: "ArrowDown", Code: "ArrowDown", VK: 40, HUD: "↓"},
	"arrowleft":  {Key: "ArrowLeft", Code: "ArrowLeft", VK: 37, HUD: "←"},
	"left":       {Key: "ArrowLeft", Code: "ArrowLeft", VK: 37, HUD: "←"},
	"arrowright": {Key: "ArrowRight", Code: "ArrowRight", VK: 39, HUD: "→"},
	"right":      {Key: "ArrowRight", Code: "ArrowRight", VK: 39, HUD: "→"},
	"home":       {Key: "Home", Code: "Home", VK: 36, HUD: "Home"},
	"end":        {Key: "End", Code: "End", VK: 35, HUD: "End"},
	"pageup":     {Key: "PageUp", Code: "PageUp", VK: 33, HUD: "PgUp"},
	"pagedown":   {Key: "PageDown", Code: "PageDown", VK: 34, HUD: "PgDn"},
}

// ParseKeyChord parses a key spec such as "Enter", "x" or "Cmd+Shift+K".
func ParseKeyChord(spec string) (KeyChord, error) {
	parts := strings.Split(spec, "+")
	mainPart := strings.TrimSpace(parts[len(parts)-1])
	if mainPart == "" {
		return KeyChord{}, fmt.Errorf("invalid key spec %q", spec)
	}
	mods, hud, err := ParseModifiers(parts[:len(parts)-1])
	if err != nil {
		return KeyChord{}, fmt.Errorf("%w in %q", err, spec)
	}
	var hudParts []string
	if hud != "" {
		hudParts = append(hudParts, hud)
	}

	if named, ok := namedKeys[strings.ToLower(mainPart)]; ok {
		named.Modifiers = mods
		hudParts = append(hudParts, named.HUD)
		named.HUD = strings.Join(hudParts, " ")
		return named, nil
	}

	runes := []rune(mainPart)
	if len(runes) != 1 {
		return KeyChord{}, fmt.Errorf("unsupported key %q in %q", mainPart, spec)
	}
	kd := singleRuneKeyDef(runes[0], mods)
	hudParts = append(hudParts, kd.HUD)
	kd.HUD = strings.Join(hudParts, " ")
	return kd, nil
}

func singleRuneKeyDef(r rune, mods int64) KeyChord {
	kd := KeyChord{Modifiers: mods}
	switch {
	case unicode.IsLetter(r):
		upper := unicode.ToUpper(r)
		keyRune := r
		switch {
		case mods&8 != 0:
			keyRune = upper
		case mods != 0:
			keyRune = unicode.ToLower(r)
		}
		kd.Key = string(keyRune)
		kd.Text = string(keyRune)
		kd.Code = "Key" + string(upper)
		kd.VK = int64(upper)
		kd.HUD = string(upper)
	case unicode.IsDigit(r):
		kd.Key = string(r)
		kd.Text = string(r)
		kd.Code = "Digit" + string(r)
		kd.VK = int64(r)
		kd.HUD = string(r)
	default:
		kd.Key = string(r)
		kd.Text = string(r)
		kd.VK = int64(r)
		kd.HUD = string(r)
	}
	return kd
}

// ParseModifiers returns the CDP modifier bits of names such as Shift or Cmd, and the label
// the key HUD shows for them.
func ParseModifiers(names []string) (int64, string, error) {
	var bits int64
	var hud []string
	for _, n := range names {
		m, ok := keyModifiers[strings.ToLower(strings.TrimSpace(n))]
		if !ok {
			return 0, "", fmt.Errorf("unknown modifier %q", n)
		}
		if bits&m.bit == 0 {
			hud = append(hud, m.hud)
		}
		bits |= m.bit
	}
	return bits, strings.Join(hud, " "), nil
}

var mouseButtons = []string{"left", "right", "middle"}

// ParseButton returns the lower-case name of a mouse button. An empty name is left.
func ParseButton(name string) (string, error) {
	if name == "" {
		return "left", nil
	}
	b := strings.ToLower(strings.TrimSpace(name))
	if !slices.Contains(mouseButtons, b) {
		return "", fmt.Errorf("button %q must be one of: %s", name, strings.Join(mouseButtons, ", "))
	}
	return b, nil
}
