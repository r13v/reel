package scene

import "testing"

func TestParseKeyChord(t *testing.T) {
	cases := []struct {
		spec string
		want KeyChord
	}{
		{"Cmd+K", KeyChord{Modifiers: 4, Code: "KeyK", Key: "k", Text: "k", VK: 'K', HUD: "⌘ K"}},
		{"Cmd+Shift+K", KeyChord{Modifiers: 12, Code: "KeyK", Key: "K", Text: "K", VK: 'K', HUD: "⌘ ⇧ K"}},
		{"Shift+a", KeyChord{Modifiers: 8, Code: "KeyA", Key: "A", Text: "A", VK: 'A', HUD: "⇧ A"}},
		{"Ctrl+A", KeyChord{Modifiers: 2, Code: "KeyA", Key: "a", Text: "a", VK: 'A', HUD: "⌃ A"}},
		{"Enter", KeyChord{Code: "Enter", Key: "Enter", Text: "\r", VK: 13, HUD: "↵ Enter"}},
	}
	for _, tc := range cases {
		got, err := ParseKeyChord(tc.spec)
		if err != nil || got != tc.want {
			t.Fatalf("ParseKeyChord(%q) = %+v, %v; want %+v", tc.spec, got, err, tc.want)
		}
	}
	for _, bad := range []string{"", "BogusMod+A", "Cmd+", "Enterr"} {
		if _, err := ParseKeyChord(bad); err == nil {
			t.Fatalf("ParseKeyChord(%q) succeeded, want error", bad)
		}
	}
}
