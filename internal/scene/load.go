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
	resolveAuthPath(s.Auth, s.Dir)
	resolveMockPaths(s.Mock, s.Dir)
	resolveActionPaths(s.Setup, s.Dir)
	for i := range s.Beats {
		resolveActionPaths(s.Beats[i].Do, s.Dir)
	}

	s.Theme = s.Theme.Trimmed()
	s.Video = s.Video.Trimmed()
	if len(s.Include) > 0 {
		inc, err := loadIncludes(s.Include, s.Dir, []string{absPath})
		if err != nil {
			return nil, err
		}
		if err := mergeOnce(&s.Clock, inc.Clock, "clock"); err != nil {
			return nil, err
		}
		if err := mergeOnce(&s.Auth, inc.Auth, "auth"); err != nil {
			return nil, err
		}
		if err := mergeEmulation(&s.Emulation, inc.Emulation); err != nil {
			return nil, err
		}
		s.Theme = inc.Theme.Merge(s.Theme)
		s.Video = inc.Video.Merge(s.Video)
		s.Hide = append(inc.Hide, s.Hide...)
		s.Mock = append(inc.Mock, s.Mock...)
		s.Setup = append(inc.Setup, s.Setup...)
		s.Beats = append(inc.Beats, s.Beats...)
	}

	if err := s.Validate(); err != nil {
		return nil, fmt.Errorf("invalid scene %s: %w", path, err)
	}
	return &s, nil
}

func loadIncludes(paths []string, baseDir string, stack []string) (includeFile, error) {
	var all includeFile
	for _, rel := range paths {
		if rel == "" {
			return includeFile{}, errors.New("include path must not be empty")
		}
		full := rel
		if !filepath.IsAbs(full) {
			full = filepath.Join(baseDir, rel)
		}
		abs, err := filepath.Abs(full)
		if err != nil {
			return includeFile{}, fmt.Errorf("resolve include %q: %w", rel, err)
		}
		if slices.Contains(stack, abs) {
			return includeFile{}, fmt.Errorf("include cycle detected: %s", abs)
		}

		raw, err := os.ReadFile(abs)
		if err != nil {
			return includeFile{}, fmt.Errorf("read include %q: %w", rel, err)
		}
		var inc includeFile
		if err := decodeStrict(raw, &inc); err != nil {
			return includeFile{}, fmt.Errorf("parse include %s: %w", rel, err)
		}
		inc.Theme = inc.Theme.Trimmed()
		inc.Video = inc.Video.Trimmed()

		incDir := filepath.Dir(abs)
		resolveAuthPath(inc.Auth, incDir)
		resolveMockPaths(inc.Mock, incDir)
		resolveActionPaths(inc.Setup, incDir)
		for i := range inc.Beats {
			resolveActionPaths(inc.Beats[i].Do, incDir)
		}

		if len(inc.Include) > 0 {
			nested, err := loadIncludes(inc.Include, incDir, append(stack, abs))
			if err != nil {
				return includeFile{}, err
			}
			if err := all.merge(nested); err != nil {
				return includeFile{}, err
			}
		}
		if err := all.merge(inc); err != nil {
			return includeFile{}, fmt.Errorf("include %s: %w", rel, err)
		}
	}
	return all, nil
}

func (f *includeFile) merge(inc includeFile) error {
	if err := mergeOnce(&f.Clock, inc.Clock, "clock"); err != nil {
		return err
	}
	if err := mergeOnce(&f.Auth, inc.Auth, "auth"); err != nil {
		return err
	}
	if err := mergeEmulation(&f.Emulation, inc.Emulation); err != nil {
		return err
	}
	f.Theme = f.Theme.Merge(inc.Theme)
	f.Video = f.Video.Merge(inc.Video)
	f.Hide = append(f.Hide, inc.Hide...)
	f.Mock = append(f.Mock, inc.Mock...)
	f.Setup = append(f.Setup, inc.Setup...)
	f.Beats = append(f.Beats, inc.Beats...)
	return nil
}

func mergeOnce[T any](dst **T, src *T, name string) error {
	if src == nil {
		return nil
	}
	if *dst != nil {
		return fmt.Errorf("%s is set in more than one file", name)
	}
	*dst = src
	return nil
}

func resolveAuthPath(a *Auth, dir string) {
	if a != nil && a.StorageState != "" && !filepath.IsAbs(a.StorageState) {
		a.StorageState = filepath.Join(dir, a.StorageState)
	}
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
		if actions[i].Mock != nil {
			actions[i].Mock.resolvePath(dir)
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
