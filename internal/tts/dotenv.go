package tts

import (
	"bufio"
	"errors"
	"os"
	"path/filepath"
	"strings"

	"github.com/r13v/reel/internal/config"
)

// Env looks up configuration values with deterministic precedence:
// 1. process environment ("env")
// 2. local .env files (".env")
// 3. user config file (~/.reel/config.yaml or REEL_CONFIG_PATH)
// Secret values are kept in memory and never logged or written to child environments.
type Env struct {
	dotenv       map[string]string
	configVals   map[string]string
	configSource string
}

// LoadEnv reads .env files from the given directories (earlier dirs take precedence)
// and user config from ~/.reel/config.yaml (or REEL_CONFIG_PATH).
// Missing files are ignored; unreadable or invalid files return an error.
func LoadEnv(dirs ...string) (Env, error) {
	vals := make(map[string]string)
	seen := make(map[string]bool)

	for _, dir := range dirs {
		if dir == "" {
			continue
		}
		abs, err := filepath.Abs(dir)
		if err != nil {
			return Env{}, err
		}
		if seen[abs] {
			continue
		}
		seen[abs] = true

		p := filepath.Join(abs, ".env")
		f, err := os.Open(p)
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err != nil {
			return Env{}, err
		}
		err = parseDotEnv(f, vals)
		_ = f.Close()
		if err != nil {
			return Env{}, err
		}
	}

	cfgPath, err := config.DefaultPath()
	if err != nil {
		return Env{}, err
	}
	cfg, exists, err := config.Load(cfgPath)
	if err != nil {
		return Env{}, err
	}

	cfgVals := make(map[string]string)
	cfgSource := "~/.reel/config.yaml"
	if strings.TrimSpace(os.Getenv("REEL_CONFIG_PATH")) != "" {
		cfgSource = cfgPath
	}
	if exists {
		populateConfigEnv(cfg, cfgVals)
	}

	return Env{
		dotenv:       vals,
		configVals:   cfgVals,
		configSource: cfgSource,
	}, nil
}

func populateConfigEnv(cfg *config.Config, dst map[string]string) {
	if cfg == nil {
		return
	}
	setIfNonEmpty := func(k, v string) {
		if v != "" {
			dst[k] = v
		}
	}
	if g, ok := cfg.Providers["gemini"]; ok {
		setIfNonEmpty("GEMINI_API_KEY", g.APIKey)
		setIfNonEmpty("GEMINI_TTS_MODEL", g.Model)
	}
	if o, ok := cfg.Providers["openai"]; ok {
		setIfNonEmpty("OPENAI_API_KEY", o.APIKey)
		setIfNonEmpty("OPENAI_TTS_MODEL", o.Model)
		setIfNonEmpty("OPENAI_BASE_URL", o.BaseURL)
	}
	if el, ok := cfg.Providers["elevenlabs"]; ok {
		setIfNonEmpty("ELEVENLABS_API_KEY", el.APIKey)
		setIfNonEmpty("ELEVENLABS_MODEL", el.Model)
	}
}

// Get returns the first non-empty value from process env, .env, or ~/.reel/config.yaml.
func (e Env) Get(key string) string {
	if v, ok := os.LookupEnv(key); ok && v != "" {
		return v
	}
	if v := e.dotenv[key]; v != "" {
		return v
	}
	return e.configVals[key]
}

// Source returns where key is resolved from ("env", ".env", "~/.reel/config.yaml", or ""),
// without exposing its value.
func (e Env) Source(key string) string {
	if v, ok := os.LookupEnv(key); ok && v != "" {
		return "env"
	}
	if e.dotenv[key] != "" {
		return ".env"
	}
	if e.configVals[key] != "" {
		if e.configSource != "" {
			return e.configSource
		}
		return "~/.reel/config.yaml"
	}
	return ""
}

func parseDotEnv(f *os.File, dst map[string]string) error {
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		line = strings.TrimPrefix(line, "export ")
		idx := strings.IndexByte(line, '=')
		if idx <= 0 {
			continue
		}
		key := strings.TrimSpace(line[:idx])
		val := strings.TrimSpace(line[idx+1:])
		if len(val) >= 2 && ((val[0] == '"' && val[len(val)-1] == '"') || (val[0] == '\'' && val[len(val)-1] == '\'')) {
			val = val[1 : len(val)-1]
		}
		if _, exists := dst[key]; !exists {
			dst[key] = val
		}
	}
	return sc.Err()
}
