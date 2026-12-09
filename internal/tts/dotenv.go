package tts

import (
	"bufio"
	"errors"
	"os"
	"path/filepath"
	"strings"
)

// Env looks up configuration values from process environment first, then .env files.
// Secret values are kept in memory and never logged or written to child environments.
type Env struct {
	dotenv map[string]string
}

// LoadEnv reads .env files from the given directories (earlier dirs take precedence).
// Missing .env files are ignored; unreadable files return an error.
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
	return Env{dotenv: vals}, nil
}

// Get returns the non-empty value from the process environment if set, otherwise from loaded .env files.
func (e Env) Get(key string) string {
	if v, ok := os.LookupEnv(key); ok && v != "" {
		return v
	}
	return e.dotenv[key]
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
