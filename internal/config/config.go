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

	"github.com/r13v/reel/internal/scene"
)

// Config holds user-level reel settings persisted in ~/.reel/config.yaml (0600).
type Config struct {
	Providers map[string]ProviderConfig `yaml:"providers,omitempty"`
	Theme     scene.Theme               `yaml:"theme,omitempty"`
}

// ProviderConfig holds credentials and defaults for a single cloud/API TTS provider.
type ProviderConfig struct {
	APIKey  string `yaml:"api_key,omitempty"`
	Model   string `yaml:"model,omitempty"`
	BaseURL string `yaml:"base_url,omitempty"`
}

// IsValidProvider reports whether name is a configurable API TTS provider.
func IsValidProvider(name string) bool {
	switch name {
	case "gemini", "openai", "elevenlabs":
		return true
	default:
		return false
	}
}

// DefaultPath returns REEL_CONFIG_PATH if set, otherwise ~/.reel/config.yaml.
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

// Load reads and strictly validates a reel config file.
// If the file does not exist, it returns an empty Config, exists=false, and nil error.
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
	if err := cfg.Validate(); err != nil {
		return nil, true, fmt.Errorf("invalid config %s: %w", path, err)
	}
	return &cfg, true, nil
}

// Validate checks provider names, field constraints, and theme hex colors.
func (c *Config) Validate() error {
	if c == nil {
		return nil
	}
	for name, p := range c.Providers {
		if !IsValidProvider(name) {
			return fmt.Errorf("unknown provider %q (expected gemini, openai, or elevenlabs)", name)
		}
		if p.BaseURL != "" {
			if name != "openai" {
				return fmt.Errorf("providers.%s.base_url is only supported for openai", name)
			}
			u, err := url.Parse(p.BaseURL)
			if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
				return fmt.Errorf("providers.openai.base_url must be a valid http:// or https:// URL")
			}
		}
	}
	return c.Theme.Validate()
}

// Save validates and atomically writes cfg to path with 0700 parent dir and 0600 file mode.
func Save(path string, cfg *Config) error {
	if cfg == nil {
		cfg = &Config{}
	}
	clean := &Config{
		Theme: cfg.Theme.Trimmed(),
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
	if len(clean.Providers) > 0 || !clean.Theme.IsZero() {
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

// CheckPermissions inspects an existing config file's mode and reports whether any group/other bits are set.
func CheckPermissions(path string) (os.FileMode, bool, error) {
	info, err := os.Stat(path)
	if err != nil {
		return 0, false, err
	}
	perm := info.Mode().Perm()
	return perm, perm&0o077 != 0, nil
}
