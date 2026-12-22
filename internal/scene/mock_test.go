package scene

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestMockIncludeOrderAndPaths(t *testing.T) {
	dir := t.TempDir()
	files := map[string]string{
		"flows/api.yaml": "mock:\n  - {url: /a, file: a.json}\nsetup:\n  - mock: {url: /b, file: b.json}\n",
		"scene.yaml": `url: http://localhost:3000
include: [flows/api.yaml]
mock:
  - {url: /a, json: null}
beats:
  - do:
      - skip: [{mock: {url: /c, file: c.json}}]
`,
	}
	for name, raw := range files {
		p := filepath.Join(dir, name)
		if err := os.MkdirAll(filepath.Dir(p), 0o750); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(raw), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	sc, err := Load(filepath.Join(dir, "scene.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, m := range sc.AllMocks() {
		rel, _ := filepath.Rel(dir, m.File)
		got = append(got, m.URL+"="+rel)
	}
	if want := "/a=flows/a.json /a= /b=flows/b.json /c=c.json"; strings.Join(got, " ") != want {
		t.Errorf("mocks = %q, want %q", strings.Join(got, " "), want)
	}
	if raw, err := sc.Mock[1].EncodeJSON(); err != nil || string(raw) != "null" {
		t.Errorf("json: null = %s, %v", raw, err)
	}
}

func TestMockValidation(t *testing.T) {
	for _, tc := range []struct{ mock, want string }{
		{`{status: 500}`, "mock.url must not be empty"},
		{`{url: /a}`, "specify json, body, file, status, abort, or passthrough"},
		{`{url: /a, json: null, body: ""}`, "specify only one of json, body, file, abort, and passthrough, got: json, body"},
		{`{url: /a, abort: true, status: 500}`, "status and headers do not apply to abort"},
		{`{url: /a, status: 101}`, "from 200 to 599"},
		{`{url: /a, status: 200, delay: 0s}`, "mock.delay must be positive"},
		{`{url: /a, status: 200, method: "GET /a"}`, "invalid HTTP method"},
		{`{url: /a, status: 200, headers: {"X(a)": a}}`, "invalid header name"},
		{`{url: /a, status: 200, headers: {X-Demo: "a\nb"}}`, "control character"},
		{`{url: /a, json: .inf}`, "mock.json (line 3)"},
	} {
		path := filepath.Join(t.TempDir(), "scene.yaml")
		raw := "url: http://localhost:3000\nmock:\n  - " + tc.mock + "\nbeats: [{do: [{pause: 1s}]}]\n"
		if err := os.WriteFile(path, []byte(raw), 0o600); err != nil {
			t.Fatal(err)
		}
		if _, err := Load(path); err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%s: got %v, want %q", tc.mock, err, tc.want)
		}
	}
}
