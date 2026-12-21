package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/r13v/reel/internal/scene"
)

func TestDefaultPathOverride(t *testing.T) {
	custom := filepath.Join(t.TempDir(), "custom.yaml")
	t.Setenv("REEL_CONFIG_PATH", custom)
	got, err := DefaultPath()
	if err != nil {
		t.Fatalf("DefaultPath failed: %v", err)
	}
	if got != custom {
		t.Fatalf("expected %q, got %q", custom, got)
	}
}

func TestLoadMissingFile(t *testing.T) {
	p := filepath.Join(t.TempDir(), "does-not-exist.yaml")
	cfg, exists, err := Load(p)
	if err != nil {
		t.Fatalf("Load missing file failed: %v", err)
	}
	if exists {
		t.Fatal("expected exists=false for missing file")
	}
	if cfg == nil || len(cfg.Providers) != 0 {
		t.Fatalf("expected empty config, got %+v", cfg)
	}
}

func TestSaveLoadRoundTripAndPermissions(t *testing.T) {
	p := filepath.Join(t.TempDir(), "nested", "config.yaml")
	want := &Config{
		Providers: map[string]ProviderConfig{
			"gemini": {
				APIKey: "gem-secret",
				Model:  "gemini-3.8-flash-tts",
			},
			"openai": {
				Model:   "kokoro",
				BaseURL: "http://127.0.0.1:8880/v1",
			},
		},
	}

	if err := Save(p, want); err != nil {
		t.Fatalf("Save failed: %v", err)
	}

	mode, tooPermissive, err := CheckPermissions(p)
	if err != nil {
		t.Fatalf("CheckPermissions failed: %v", err)
	}
	if mode != 0o600 || tooPermissive {
		t.Fatalf("expected 0600 (tooPermissive=false), got %04o (%v)", mode, tooPermissive)
	}

	if err := os.Chmod(p, 0o644); err != nil {
		t.Fatal(err)
	}
	mode, tooPermissive, err = CheckPermissions(p)
	if err != nil {
		t.Fatalf("CheckPermissions after chmod failed: %v", err)
	}
	if mode != 0o644 || !tooPermissive {
		t.Fatalf("expected 0644 (tooPermissive=true), got %04o (%v)", mode, tooPermissive)
	}

	got, exists, err := Load(p)
	if err != nil {
		t.Fatalf("Load failed: %v", err)
	}
	if !exists {
		t.Fatal("expected exists=true")
	}
	if got.Providers["gemini"] != want.Providers["gemini"] {
		t.Fatalf("gemini mismatch: got %+v want %+v", got.Providers["gemini"], want.Providers["gemini"])
	}
	if got.Providers["openai"] != want.Providers["openai"] {
		t.Fatalf("openai mismatch: got %+v want %+v", got.Providers["openai"], want.Providers["openai"])
	}
}

func TestLoadValidationErrors(t *testing.T) {
	cases := []struct {
		name    string
		yaml    string
		wantErr string
	}{
		{
			name:    "unknown top-level field",
			yaml:    "unknown_key: true\n",
			wantErr: "unknown_key",
		},
		{
			name:    "unknown provider field",
			yaml:    "providers:\n  gemini:\n    bogus: 1\n",
			wantErr: "bogus",
		},
		{
			name:    "unknown provider name",
			yaml:    "providers:\n  polly:\n    api_key: x\n",
			wantErr: "unknown provider",
		},
		{
			name:    "base_url on gemini",
			yaml:    "providers:\n  gemini:\n    base_url: http://127.0.0.1:8080\n",
			wantErr: "only supported for openai",
		},
		{
			name:    "invalid openai base_url",
			yaml:    "providers:\n  openai:\n    base_url: ftp://invalid\n",
			wantErr: "valid http:// or https:// URL",
		},
		{
			name:    "trailing YAML document",
			yaml:    "providers:\n  gemini:\n    model: m\n---\nproviders:\n  openai:\n    model: o\n",
			wantErr: "unexpected trailing YAML document",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			p := filepath.Join(t.TempDir(), "config.yaml")
			if err := os.WriteFile(p, []byte(tc.yaml), 0o600); err != nil {
				t.Fatal(err)
			}
			_, _, err := Load(p)
			if err == nil || !strings.Contains(err.Error(), tc.wantErr) {
				t.Fatalf("expected error containing %q, got %v", tc.wantErr, err)
			}
		})
	}
}

func TestLoadCommentOnlyAndTrimmedWhitespace(t *testing.T) {
	t.Run("comment only", func(t *testing.T) {
		p := filepath.Join(t.TempDir(), "config.yaml")
		if err := os.WriteFile(p, []byte("# comment only\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		cfg, exists, err := Load(p)
		if err != nil || !exists || len(cfg.Providers) != 0 {
			t.Fatalf("expected empty existing config for comment-only file, got exists=%v cfg=%+v err=%v", exists, cfg, err)
		}
	})

	t.Run("whitespace fields trimmed", func(t *testing.T) {
		p := filepath.Join(t.TempDir(), "config.yaml")
		raw := "providers:\n  gemini:\n    api_key: \"  key-1  \"\n    model: \"   \"\n  openai:\n    base_url: \"   \"\n"
		if err := os.WriteFile(p, []byte(raw), 0o600); err != nil {
			t.Fatal(err)
		}
		cfg, exists, err := Load(p)
		if err != nil || !exists {
			t.Fatalf("Load failed: exists=%v err=%v", exists, err)
		}
		if cfg.Providers["gemini"].APIKey != "key-1" || cfg.Providers["gemini"].Model != "" {
			t.Fatalf("expected trimmed gemini fields, got %+v", cfg.Providers["gemini"])
		}
		if cfg.Providers["openai"].BaseURL != "" {
			t.Fatalf("expected whitespace-only base_url trimmed to empty, got %+v", cfg.Providers["openai"])
		}
	})
}

func TestSaveLoadThemeAndValidation(t *testing.T) {
	p := filepath.Join(t.TempDir(), "config.yaml")
	want := scene.Theme{Accent: "#ec4899", Background: "#0b0f19", Text: "#f1f5f9"}
	if err := Save(p, &Config{Theme: want}); err != nil {
		t.Fatalf("Save theme failed: %v", err)
	}
	got, exists, err := Load(p)
	if err != nil || !exists {
		t.Fatalf("Load theme failed: exists=%v err=%v", exists, err)
	}
	if got.Theme != want {
		t.Fatalf("theme mismatch: got %+v want %+v", got.Theme, want)
	}

	if err := Save(p, &Config{Theme: scene.Theme{Accent: "blue"}}); err == nil || !strings.Contains(err.Error(), "theme.accent") {
		t.Fatalf("expected invalid hex error on Save, got %v", err)
	}
}

func TestSaveLoadVideoAndValidation(t *testing.T) {
	p := filepath.Join(t.TempDir(), "config.yaml")
	crf := 18
	rev := false
	want := scene.Video{
		Preset:  scene.PresetFast,
		Size:    &scene.Size{Width: 1280, Height: 720},
		FPS:     30,
		CRF:     &crf,
		Review:  &rev,
		Capture: scene.VideoCapture{Quality: 88},
	}
	if err := Save(p, &Config{Video: want}); err != nil {
		t.Fatalf("Save video failed: %v", err)
	}
	got, exists, err := Load(p)
	if err != nil || !exists {
		t.Fatalf("Load video failed: exists=%v err=%v", exists, err)
	}
	if got.Video.Preset != want.Preset || got.Video.FPS != want.FPS || got.Video.Size == nil || *got.Video.Size != *want.Size || got.Video.CRF == nil || *got.Video.CRF != crf || got.Video.Review == nil || *got.Video.Review != rev || got.Video.Capture.Quality != want.Capture.Quality {
		t.Fatalf("video mismatch: got %+v want %+v", got.Video, want)
	}

	if err := Save(p, &Config{Video: scene.Video{Preset: "bogus"}}); err == nil || !strings.Contains(err.Error(), "video.preset") {
		t.Fatalf("expected invalid preset error on Save, got %v", err)
	}
}
