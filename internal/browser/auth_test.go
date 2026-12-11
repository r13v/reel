package browser

import "testing"

func TestHeaderPatternUsesCanonicalOrigin(t *testing.T) {
	for raw, want := range map[string]string{
		"http://LOCALHOST:3000/tasks":  "http://localhost:3000/*",
		"HTTPS://App.Example.com:443/": "https://app.example.com/*",
		"http://example.com:80":        "http://example.com/*",
		"https://example.com:8443/a":   "https://example.com:8443/*",
		"http://[::1]:8080/":           "http://[::1]:8080/*",
	} {
		got, err := headerPattern(raw)
		if err != nil {
			t.Fatalf("%s: %v", raw, err)
		}
		if got != want {
			t.Errorf("%s: pattern %q, want %q", raw, got, want)
		}
	}
}
