package scene

import (
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"unicode"

	"gopkg.in/yaml.v3"
)

type Mock struct {
	URL          string            `yaml:"url"`
	Method       string            `yaml:"method,omitempty"`
	BodyContains string            `yaml:"bodyContains,omitempty"`
	Status       int               `yaml:"status,omitempty"`
	Headers      map[string]string `yaml:"headers,omitempty"`
	JSON         yaml.Node         `yaml:"json,omitempty"`
	Body         *string           `yaml:"body,omitempty"`
	File         string            `yaml:"file,omitempty"`
	Abort        bool              `yaml:"abort,omitempty"`
	Passthrough  bool              `yaml:"passthrough,omitempty"`
	Delay        *Duration         `yaml:"delay,omitempty"`
	Every        *Duration         `yaml:"every,omitempty"`
}

func (m Mock) EncodeJSON() ([]byte, error) {
	quoteTimestamps(&m.JSON)
	var v any
	if err := m.JSON.Decode(&v); err != nil {
		return nil, err
	}
	return json.Marshal(v)
}

func quoteTimestamps(n *yaml.Node) {
	if n.Kind == yaml.ScalarNode && n.ShortTag() == "!!timestamp" {
		n.Tag = "!!str"
	}
	for _, c := range n.Content {
		quoteTimestamps(c)
	}
}

func (s *Scene) AllMocks() []Mock {
	all := append([]Mock(nil), s.Mock...)
	for _, actions := range s.actionLists() {
		all = append(all, actionMocks(actions)...)
	}
	return all
}

func actionMocks(actions []Action) []Mock {
	var all []Mock
	for _, a := range actions {
		if a.Mock != nil {
			all = append(all, *a.Mock)
		}
		all = append(all, actionMocks(a.Skip)...)
	}
	return all
}

func (m *Mock) resolvePath(dir string) {
	if m.File != "" && !filepath.IsAbs(m.File) {
		m.File = filepath.Join(dir, m.File)
	}
}

func resolveMockPaths(mocks []Mock, dir string) {
	for i := range mocks {
		mocks[i].resolvePath(dir)
	}
}

func (m Mock) Validate() error {
	if strings.TrimSpace(m.URL) == "" {
		return errors.New("mock.url must not be empty")
	}
	if strings.ContainsFunc(m.Method, func(r rune) bool { return !unicode.IsLetter(r) }) {
		return fmt.Errorf("mock.method: invalid HTTP method %q", m.Method)
	}
	if m.Delay != nil && m.Delay.Duration <= 0 {
		return errors.New("mock.delay must be positive")
	}
	if m.Every != nil && m.Every.Duration <= 0 {
		return errors.New("mock.every must be positive")
	}
	if m.Status != 0 && (m.Status < 200 || m.Status > 599) {
		return errors.New("mock.status must be an HTTP status from 200 to 599")
	}
	for name, value := range m.Headers {
		if !validHeaderName(name) {
			return fmt.Errorf("mock.headers: invalid header name %q", name)
		}
		if m.Every != nil && strings.EqualFold(name, "Set-Cookie") {
			return errors.New("mock.headers: Set-Cookie does not work with every")
		}
		if strings.ContainsFunc(value, unicode.IsControl) {
			return fmt.Errorf("mock.headers.%s: the value has a line break or another control character", name)
		}
	}
	return m.validateAnswer()
}

func (m Mock) validateAnswer() error {
	var set []string
	for _, a := range []struct {
		name string
		set  bool
	}{
		{"json", !m.JSON.IsZero()},
		{"body", m.Body != nil},
		{"file", m.File != ""},
		{"abort", m.Abort},
		{"passthrough", m.Passthrough},
	} {
		if a.set {
			set = append(set, a.name)
		}
	}
	if len(set) > 1 {
		return fmt.Errorf("mock: specify only one of json, body, file, abort, and passthrough, got: %s", strings.Join(set, ", "))
	}
	if len(set) == 0 && m.Status == 0 {
		return errors.New("mock: specify json, body, file, status, abort, or passthrough")
	}
	if (m.Abort || m.Passthrough) && (m.Status != 0 || len(m.Headers) > 0) {
		return fmt.Errorf("mock: status and headers do not apply to %s", set[0])
	}
	if m.Every != nil && m.Body == nil && m.File == "" {
		return errors.New("mock.every applies only to body and file")
	}
	if m.Body != nil {
		if _, err := m.Events([]byte(*m.Body)); err != nil {
			return fmt.Errorf("mock.body: %w", err)
		}
	}
	if !m.JSON.IsZero() {
		if _, err := m.EncodeJSON(); err != nil {
			return fmt.Errorf("mock.json (line %d): %w", m.JSON.Line, err)
		}
	}
	return nil
}

func validHeaderName(name string) bool {
	return name != "" && !strings.ContainsFunc(name, func(r rune) bool {
		letterOrDigit := (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9')
		return !letterOrDigit && !strings.ContainsRune("!#$%&'*+-.^_`|~", r)
	})
}
