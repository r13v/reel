package scene

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"gopkg.in/yaml.v3"
)

// Load reads, merges includes, and validates a scene YAML file.
func Load(path string) (*Scene, error) {
	absPath, err := filepath.Abs(path)
	if err != nil {
		return nil, fmt.Errorf("resolve scene path %q: %w", path, err)
	}
	raw, err := os.ReadFile(absPath)
	if err != nil {
		return nil, fmt.Errorf("read scene %q: %w", path, err)
	}

	var s Scene
	if err := decodeStrict(raw, &s); err != nil {
		return nil, fmt.Errorf("parse %s: %w", path, err)
	}
	s.Dir = filepath.Dir(absPath)
	if strings.HasPrefix(s.URL, "file:") && !strings.HasPrefix(s.URL, "file://") {
		rel := strings.TrimPrefix(s.URL, "file:")
		if rel != "" {
			resolved := rel
			if !filepath.IsAbs(resolved) {
				resolved = filepath.Join(s.Dir, resolved)
			}
			s.URL = (&url.URL{Scheme: "file", Path: resolved}).String()
		}
	}
	resolveActionPaths(s.Setup, s.Dir)
	for i := range s.Beats {
		resolveActionPaths(s.Beats[i].Do, s.Dir)
	}

	if len(s.Include) > 0 {
		incHide, incSetup, incBeats, err := loadIncludes(s.Include, s.Dir, []string{absPath})
		if err != nil {
			return nil, err
		}
		s.Hide = append(incHide, s.Hide...)
		s.Setup = append(incSetup, s.Setup...)
		s.Beats = append(incBeats, s.Beats...)
	}

	if err := s.Validate(); err != nil {
		return nil, fmt.Errorf("invalid scene %s: %w", path, err)
	}
	return &s, nil
}

func loadIncludes(paths []string, baseDir string, stack []string) ([]string, []Action, []Beat, error) {
	var allHide []string
	var allSetup []Action
	var allBeats []Beat

	for _, rel := range paths {
		if rel == "" {
			return nil, nil, nil, errors.New("include path must not be empty")
		}
		full := rel
		if !filepath.IsAbs(full) {
			full = filepath.Join(baseDir, rel)
		}
		abs, err := filepath.Abs(full)
		if err != nil {
			return nil, nil, nil, fmt.Errorf("resolve include %q: %w", rel, err)
		}
		if slices.Contains(stack, abs) {
			return nil, nil, nil, fmt.Errorf("include cycle detected: %s", abs)
		}

		raw, err := os.ReadFile(abs)
		if err != nil {
			return nil, nil, nil, fmt.Errorf("read include %q: %w", rel, err)
		}
		var inc includeFile
		if err := decodeStrict(raw, &inc); err != nil {
			return nil, nil, nil, fmt.Errorf("parse include %s: %w", rel, err)
		}

		incDir := filepath.Dir(abs)
		resolveActionPaths(inc.Setup, incDir)
		for i := range inc.Beats {
			resolveActionPaths(inc.Beats[i].Do, incDir)
		}

		if len(inc.Include) > 0 {
			h, st, b, err := loadIncludes(inc.Include, incDir, append(stack, abs))
			if err != nil {
				return nil, nil, nil, err
			}
			allHide = append(allHide, h...)
			allSetup = append(allSetup, st...)
			allBeats = append(allBeats, b...)
		}

		allHide = append(allHide, inc.Hide...)
		allSetup = append(allSetup, inc.Setup...)
		allBeats = append(allBeats, inc.Beats...)
	}
	return allHide, allSetup, allBeats, nil
}

func resolveActionPaths(actions []Action, dir string) {
	for i := range actions {
		if actions[i].Upload != nil {
			for j, f := range actions[i].Upload.Files {
				if f != "" && !filepath.IsAbs(f) {
					actions[i].Upload.Files[j] = filepath.Join(dir, f)
				}
			}
		}
		if len(actions[i].Skip) > 0 {
			resolveActionPaths(actions[i].Skip, dir)
		}
	}
}

func decodeStrict(raw []byte, dst any) error {
	dec := yaml.NewDecoder(bytes.NewReader(raw))
	dec.KnownFields(true)
	if err := dec.Decode(dst); err != nil {
		if errors.Is(err, io.EOF) {
			return errors.New("empty YAML document")
		}
		return err
	}
	var extra any
	if err := dec.Decode(&extra); !errors.Is(err, io.EOF) {
		return errors.New("unexpected trailing YAML document")
	}
	return nil
}
