package main

import (
	"fmt"
	"os"
	"regexp"
	"strings"
	"unicode"

	"github.com/r13v/reel/internal/browser"
	"github.com/r13v/reel/internal/scene"
	"github.com/r13v/reel/internal/tts"
)

var envRef = regexp.MustCompile(`\$\{([A-Za-z_][A-Za-z0-9_]*)\}`)

// sceneAuth resolves the auth of sc for the browser: each ${VAR} in a header value comes from
// the environment or .env, and the storage state file is read.
func sceneAuth(sc *scene.Scene) (*browser.Auth, error) {
	if sc.Auth == nil {
		return nil, nil
	}
	auth := &browser.Auth{}
	if len(sc.Auth.Headers) > 0 {
		cwd, err := os.Getwd()
		if err != nil {
			return nil, err
		}
		env, err := tts.LoadEnv(cwd, sc.Dir)
		if err != nil {
			return nil, fmt.Errorf("load config/.env: %w", err)
		}
		auth.Headers = make(map[string]string, len(sc.Auth.Headers))
		for name, value := range sc.Auth.Headers {
			var missing string
			auth.Headers[name] = envRef.ReplaceAllStringFunc(value, func(ref string) string {
				key := envRef.FindStringSubmatch(ref)[1]
				v := env.Get(key)
				if v == "" && missing == "" {
					missing = key
				}
				return v
			})
			if missing != "" {
				return nil, fmt.Errorf("auth.headers.%s: %s is not set in the environment or .env", name, missing)
			}
			if strings.ContainsFunc(auth.Headers[name], unicode.IsControl) {
				return nil, fmt.Errorf("auth.headers.%s: the value has a line break or another control character", name)
			}
		}
	}
	if sc.Auth.StorageState != "" {
		st, err := browser.ReadStorageState(sc.Auth.StorageState)
		if err != nil {
			return nil, fmt.Errorf("auth.storageState: %w", err)
		}
		auth.Storage = st
	}
	return auth, nil
}
