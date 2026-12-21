package config

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"net/url"
	"os"
	"path/filepath"
	"strings"

	"gopkg.in/yaml.v3"

	"github.com/r13v/reel/internal/provider"
	"github.com/r13v/reel/internal/scene"
)

type Config struct {
	Providers map[string]ProviderConfig `yaml:"providers,omitempty"`
	Theme     scene.Theme               `yaml:"theme,omitempty"`
	Video     scene.Video               `yaml:"video,omitempty"`
}

type ProviderConfig struct {
	APIKey  string `yaml:"api_key,omitempty"`
	Model   string `yaml:"model,omitempty"`
	BaseURL string `yaml:"base_url,omitempty"`
}

func DefaultPath() (string, error) {
	if custom := strings.TrimSpace(os.Getenv("REEL_CONFIG_PATH")); custom != "" {
		return custom, nil
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return "", fmt.Errorf("resolve home directory: %w", err)
	}
	return filepath.Join(home, ".reel", "config.yaml"), nil
}

func Load(path string) (*Config, bool, error) {
	raw, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return &Config{}, false, nil
	}
	if err != nil {
		return nil, false, fmt.Errorf("read config %s: %w", path, err)
	}
	if len(bytes.TrimSpace(raw)) == 0 {
		return &Config{}, true, nil
	}

	var cfg Config
	dec := yaml.NewDecoder(bytes.NewReader(raw))
	dec.KnownFields(true)
	if err := dec.Decode(&cfg); err != nil {
		if errors.Is(err, io.EOF) {
			return &Config{}, true, nil
		}
		return nil, true, fmt.Errorf("parse config %s: %w", path, err)
	}
	var extra any
	if err := dec.Decode(&extra); !errors.Is(err, io.EOF) {
		if err == nil {
			return nil, true, fmt.Errorf("parse config %s: unexpected trailing YAML document", path)
		}
		return nil, true, fmt.Errorf("parse config %s: %w", path, err)
	}
	for name, p := range cfg.Providers {
		p.APIKey = strings.TrimSpace(p.APIKey)
		p.Model = strings.TrimSpace(p.Model)
		p.BaseURL = strings.TrimSpace(p.BaseURL)
		cfg.Providers[name] = p
	}
	cfg.Theme = cfg.Theme.Trimmed()
	cfg.Video = cfg.Video.Trimmed()
	if err := cfg.Validate(); err != nil {
		return nil, true, fmt.Errorf("invalid config %s: %w", path, err)
	}
	return &cfg, true, nil
}

func (c *Config) Validate() error {
	if c == nil {
		return nil
	}
	for name, p := range c.Providers {
		spec, ok := provider.LookupCloud(name)
		if !ok {
			return fmt.Errorf("unknown provider %q (expected %s)", name, provider.CloudNames(", "))
		}
		if p.BaseURL != "" {
			if !spec.HasBaseURL() {
				return fmt.Errorf("providers.%s.base_url is only supported for %s", name, provider.BaseURLNames())
			}
			u, err := url.Parse(p.BaseURL)
			if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
				return fmt.Errorf("providers.%s.base_url must be a valid http:// or https:// URL", name)
			}
		}
	}
	if err := c.Theme.Validate(); err != nil {
		return err
	}
	return c.Video.Validate()
}

func Save(path string, cfg *Config) error {
	if cfg == nil {
		cfg = &Config{}
	}
	clean := &Config{
		Theme: cfg.Theme.Trimmed(),
		Video: cfg.Video.Trimmed(),
	}
	for name, p := range cfg.Providers {
		p.APIKey = strings.TrimSpace(p.APIKey)
		p.Model = strings.TrimSpace(p.Model)
		p.BaseURL = strings.TrimSpace(p.BaseURL)
		if p.APIKey == "" && p.Model == "" && p.BaseURL == "" {
			continue
		}
		if clean.Providers == nil {
			clean.Providers = make(map[string]ProviderConfig)
		}
		clean.Providers[name] = p
	}
	if err := clean.Validate(); err != nil {
		return err
	}

	var data []byte
	if len(clean.Providers) > 0 || !clean.Theme.IsZero() || !clean.Video.IsZero() {
		var err error
		data, err = yaml.Marshal(clean)
		if err != nil {
			return fmt.Errorf("marshal config: %w", err)
		}
	} else {
		data = []byte("{}\n")
	}

	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return fmt.Errorf("create config directory %s: %w", dir, err)
	}
	tmp, err := os.CreateTemp(dir, ".config-*.tmp")
	if err != nil {
		return fmt.Errorf("create temp config file: %w", err)
	}
	tmpName := tmp.Name()
	cleanup := true
	defer func() {
		if cleanup {
			_ = os.Remove(tmpName)
		}
	}()

	if err := tmp.Chmod(0o600); err != nil {
		_ = tmp.Close()
		return fmt.Errorf("chmod temp config file: %w", err)
	}
	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		return fmt.Errorf("write temp config file: %w", err)
	}
	if err := tmp.Close(); err != nil {
		return fmt.Errorf("close temp config file: %w", err)
	}
	if err := os.Rename(tmpName, path); err != nil {
		return fmt.Errorf("replace config file %s: %w", path, err)
	}
	cleanup = false
	return nil
}

func CheckPermissions(path string) (os.FileMode, bool, error) {
	info, err := os.Stat(path)
	if err != nil {
		return 0, false, err
	}
	perm := info.Mode().Perm()
	return perm, perm&0o077 != 0, nil
}
