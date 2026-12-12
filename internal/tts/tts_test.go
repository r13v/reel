package tts

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/r13v/reel/internal/config"
	"github.com/r13v/reel/internal/provider"
	"github.com/r13v/reel/internal/scene"
)

func makeTestPCM(samples int) []byte {
	out := make([]byte, samples*2)
	for i := 0; i < samples; i++ {
		out[i*2] = byte(i & 0xff)
		out[i*2+1] = byte((i >> 8) & 0x0f)
	}
	return out
}

func TestSayProviderAndCache(t *testing.T) {
	if runtime.GOOS != "darwin" {
		if _, err := NewSynthesizer(scene.Voice{Provider: "say"}, Env{}, WithCacheDir(t.TempDir())); err == nil || !strings.Contains(err.Error(), "macOS-only") {
			t.Fatalf("expected macOS-only error on %s, got %v", runtime.GOOS, err)
		}
		return
	}
	cacheDir := t.TempDir()
	s, err := NewSynthesizer(scene.Voice{Provider: "say"}, Env{}, WithCacheDir(cacheDir))
	if err != nil {
		t.Fatalf("NewSynthesizer(say) failed: %v", err)
	}

	res1, err := s.Synthesize(context.Background(), "Filter to open tasks.")
	if err != nil {
		t.Fatalf("first Synthesize failed: %v", err)
	}
	if res1.Cached {
		t.Fatal("expected first call not to be cached")
	}
	if res1.PCM.SampleRate != 24000 || res1.PCM.Channels != 1 {
		t.Fatalf("unexpected say format: %dHz %dch", res1.PCM.SampleRate, res1.PCM.Channels)
	}
	if res1.PCM.Duration() < 300*time.Millisecond {
		t.Fatalf("unexpectedly short say audio: %v", res1.PCM.Duration())
	}

	var calls atomic.Int32
	s.provider = providerFunc(func(context.Context, Request) (PCM, error) {
		calls.Add(1)
		return PCM{}, nil
	})

	res2, err := s.Synthesize(context.Background(), "Filter to open tasks.")
	if err != nil {
		t.Fatalf("second Synthesize failed: %v", err)
	}
	if !res2.Cached {
		t.Fatal("expected second call to hit cache")
	}
	if calls.Load() != 0 {
		t.Fatalf("provider should not have been called on cache hit, got %d calls", calls.Load())
	}
	if len(res2.PCM.Data) != len(res1.PCM.Data) {
		t.Fatalf("cached PCM length mismatch: %d vs %d", len(res2.PCM.Data), len(res1.PCM.Data))
	}
}

func TestEspeakProviderAndCache(t *testing.T) {
	t.Run("missing binary fails fast", func(t *testing.T) {
		t.Setenv("PATH", t.TempDir())
		if _, err := NewSynthesizer(scene.Voice{Provider: "espeak"}, Env{}, WithCacheDir(t.TempDir())); err == nil || !strings.Contains(err.Error(), "espeak-ng") {
			t.Fatalf("expected missing espeak-ng error, got %v", err)
		}
	})

	t.Run("stubbed espeak-ng synthesizes and caches", func(t *testing.T) {
		binDir := t.TempDir()
		fixtureWAV := filepath.Join(binDir, "fixture.wav")
		rawWAV, err := EncodeWAV(PCM{SampleRate: 22050, Channels: 1, Data: makeTestPCM(4410)})
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(fixtureWAV, rawWAV, 0o600); err != nil {
			t.Fatal(err)
		}
		stubScript := `#!/bin/sh
set -eu
in_file=""
out_file=""
voice=""
while [ "$#" -gt 0 ]; do
  case "$1" in
    -f) in_file="$2"; shift 2 ;;
    -w) out_file="$2"; shift 2 ;;
    -v) voice="$2"; shift 2 ;;
    *) shift ;;
  esac
done
[ -s "$in_file" ] || exit 2
[ "$voice" = "ru" ] || exit 3
cp "` + fixtureWAV + `" "$out_file"
`
		stubPath := filepath.Join(binDir, "espeak-ng")
		if err := os.WriteFile(stubPath, []byte(stubScript), 0o755); err != nil {
			t.Fatal(err)
		}
		t.Setenv("PATH", binDir+":/usr/bin:/bin")

		s, err := NewSynthesizer(scene.Voice{Provider: "espeak", Voice: "ru"}, Env{}, WithCacheDir(t.TempDir()))
		if err != nil {
			t.Fatalf("NewSynthesizer(espeak) failed: %v", err)
		}
		res1, err := s.Synthesize(context.Background(), "Привет из reel.")
		if err != nil {
			t.Fatalf("espeak Synthesize failed: %v", err)
		}
		if res1.Cached || res1.PCM.SampleRate != 22050 || res1.PCM.Duration() != 200*time.Millisecond {
			t.Fatalf("unexpected espeak result: cached=%v rate=%d dur=%v", res1.Cached, res1.PCM.SampleRate, res1.PCM.Duration())
		}
		res2, err := s.Synthesize(context.Background(), "Привет из reel.")
		if err != nil || !res2.Cached {
			t.Fatalf("expected espeak cache hit, got cached=%v err=%v", res2.Cached, err)
		}
	})

	if _, err := exec.LookPath("espeak-ng"); err != nil {
		return
	}
	t.Run("real espeak-ng binary", func(t *testing.T) {
		s, err := NewSynthesizer(scene.Voice{Provider: "espeak"}, Env{}, WithCacheDir(t.TempDir()))
		if err != nil {
			t.Fatalf("NewSynthesizer(espeak) failed: %v", err)
		}
		res, err := s.Synthesize(context.Background(), "Filter to open tasks.")
		if err != nil || res.PCM.Duration() < 200*time.Millisecond {
			t.Fatalf("unexpected real espeak result: dur=%v err=%v", res.PCM.Duration(), err)
		}
	})
}

type providerFunc func(context.Context, Request) (PCM, error)

func (f providerFunc) Synthesize(ctx context.Context, req Request) (PCM, error) {
	return f(ctx, req)
}

func TestGeminiProvider(t *testing.T) {
	pcmBytes := makeTestPCM(2400)
	wavBytes, err := EncodeWAV(PCM{SampleRate: 24000, Channels: 1, Data: pcmBytes})
	if err != nil {
		t.Fatal(err)
	}

	cases := []struct {
		name     string
		mimeType string
		payload  []byte
		wantErr  string
	}{
		{name: "wav container (gemini 3.8)", mimeType: "audio/wav", payload: wavBytes},
		{name: "raw L16 PCM (gemini 2.5)", mimeType: "audio/L16;codec=pcm;rate=24000", payload: pcmBytes},
		{name: "raw L16 missing rate", mimeType: "audio/L16;codec=pcm", payload: pcmBytes, wantErr: "missing valid rate"},
		{name: "unsupported mimeType", mimeType: "audio/mpeg", payload: pcmBytes, wantErr: "unsupported gemini audio mimeType"},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var gotPath, gotKey string
			var gotBody geminiRequest

			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				gotPath = r.URL.Path
				gotKey = r.Header.Get("x-goog-api-key")
				if err := json.NewDecoder(r.Body).Decode(&gotBody); err != nil {
					http.Error(w, err.Error(), http.StatusBadRequest)
					return
				}
				resp := map[string]any{
					"candidates": []map[string]any{{
						"content": map[string]any{
							"parts": []map[string]any{{
								"inlineData": map[string]any{
									"mimeType": tc.mimeType,
									"data":     base64.StdEncoding.EncodeToString(tc.payload),
								},
							}},
						},
					}},
				}
				_ = json.NewEncoder(w).Encode(resp)
			}))
			defer srv.Close()

			env := Env{dotenv: map[string]string{
				"GEMINI_API_KEY":   "test-gem-key",
				"GEMINI_TTS_MODEL": "gemini-test-tts",
			}}
			s, err := NewSynthesizer(
				scene.Voice{Provider: "gemini", Voice: "Kore", Style: "calm, friendly"},
				env,
				WithCacheDir(t.TempDir()),
				WithEndpoint(srv.URL),
			)
			if err != nil {
				t.Fatalf("NewSynthesizer failed: %v", err)
			}

			res, err := s.Synthesize(context.Background(), "Hello from reel.")
			if tc.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), tc.wantErr) {
					t.Fatalf("expected error containing %q, got %v", tc.wantErr, err)
				}
				return
			}
			if err != nil {
				t.Fatalf("Synthesize failed: %v", err)
			}
			if gotPath != "/v1beta/models/gemini-test-tts:generateContent" {
				t.Fatalf("unexpected request path: %q", gotPath)
			}
			if gotKey != "test-gem-key" {
				t.Fatalf("unexpected api key header: %q", gotKey)
			}
			if gotBody.GenerationConfig.SpeechConfig.VoiceConfig.PrebuiltVoiceConfig.VoiceName != "Kore" {
				t.Fatalf("unexpected voice name: %+v", gotBody.GenerationConfig)
			}
			part := gotBody.Contents[0].Parts[0]
			if part.Text != "Hello from reel." {
				t.Fatalf("expected verbatim text without style prefix, got %q", part.Text)
			}
			if part.SpeechMetadata == nil || part.SpeechMetadata.Style != "calm, friendly" {
				t.Fatalf("expected speechMetadata.style = %q, got %+v", "calm, friendly", part.SpeechMetadata)
			}
			if res.PCM.Duration() != 100*time.Millisecond || len(res.PCM.Data) != len(pcmBytes) {
				t.Fatalf("unexpected PCM: dur=%v len=%d (want 100ms, %d bytes)", res.PCM.Duration(), len(res.PCM.Data), len(pcmBytes))
			}
		})
	}
}

func TestElevenLabsProvider(t *testing.T) {
	pcmBytes := makeTestPCM(4800)
	var gotPath, gotQuery, gotKey string
	var gotBody elevenlabsRequest

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotPath = r.URL.Path
		gotQuery = r.URL.RawQuery
		gotKey = r.Header.Get("xi-api-key")
		_ = json.NewDecoder(r.Body).Decode(&gotBody)
		_, _ = w.Write(pcmBytes)
	}))
	defer srv.Close()

	env := Env{dotenv: map[string]string{
		"ELEVENLABS_API_KEY": "test-el-key",
	}}
	s, err := NewSynthesizer(
		scene.Voice{Provider: "elevenlabs", Voice: "voice-123", Model: "eleven_multilingual_v2"},
		env,
		WithCacheDir(t.TempDir()),
		WithEndpoint(srv.URL),
	)
	if err != nil {
		t.Fatalf("NewSynthesizer failed: %v", err)
	}

	res, err := s.Synthesize(context.Background(), "Save the view.")
	if err != nil {
		t.Fatalf("Synthesize failed: %v", err)
	}
	if gotPath != "/v1/text-to-speech/voice-123" || gotQuery != "output_format=pcm_24000" {
		t.Fatalf("unexpected request: %s?%s", gotPath, gotQuery)
	}
	if gotKey != "test-el-key" {
		t.Fatalf("unexpected xi-api-key: %q", gotKey)
	}
	if gotBody.ModelID != "eleven_multilingual_v2" || gotBody.Text != "Save the view." {
		t.Fatalf("unexpected body: %+v", gotBody)
	}
	if res.PCM.Duration() != 200*time.Millisecond {
		t.Fatalf("expected 200ms duration, got %v", res.PCM.Duration())
	}
}

func TestOpenAIProviderAndLocalBaseURL(t *testing.T) {
	pcmBytes := makeTestPCM(2400)
	var gotPath, gotAuth string
	var gotBody openaiRequest

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotPath = r.URL.Path
		gotAuth = r.Header.Get("Authorization")
		_ = json.NewDecoder(r.Body).Decode(&gotBody)
		_, _ = w.Write(pcmBytes)
	}))
	defer srv.Close()

	s, err := NewSynthesizer(
		scene.Voice{
			Provider: "openai",
			Voice:    "af_heart",
			Model:    "kokoro",
			Style:    "clear",
			BaseURL:  srv.URL + "/v1",
		},
		Env{},
		WithCacheDir(t.TempDir()),
	)
	if err != nil {
		t.Fatalf("NewSynthesizer(openai custom baseUrl) failed: %v", err)
	}

	res, err := s.Synthesize(context.Background(), "Local server test.")
	if err != nil {
		t.Fatalf("Synthesize failed: %v", err)
	}
	if gotPath != "/v1/audio/speech" {
		t.Fatalf("unexpected path: %q", gotPath)
	}
	if gotAuth != "" {
		t.Fatalf("expected empty Authorization when no key set, got %q", gotAuth)
	}
	if gotBody.Model != "kokoro" || gotBody.Voice != "af_heart" || gotBody.ResponseFormat != "pcm" || gotBody.Instructions != "clear" {
		t.Fatalf("unexpected request body: %+v", gotBody)
	}
	if res.PCM.Duration() != 100*time.Millisecond {
		t.Fatalf("expected 100ms duration, got %v", res.PCM.Duration())
	}
}

func TestProviderHTTPError(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		http.Error(w, "invalid api key", http.StatusUnauthorized)
	}))
	defer srv.Close()

	env := Env{dotenv: map[string]string{
		"OPENAI_API_KEY": "bad",
	}}
	s, err := NewSynthesizer(
		scene.Voice{Provider: "openai", Voice: "alloy", Model: "gpt-tts"},
		env,
		WithCacheDir(t.TempDir()),
		WithEndpoint(srv.URL),
	)
	if err != nil {
		t.Fatalf("NewSynthesizer failed: %v", err)
	}
	_, err = s.Synthesize(context.Background(), "fail please")
	if err == nil || !strings.Contains(err.Error(), "HTTP 401") {
		t.Fatalf("expected HTTP 401 error, got %v", err)
	}
}

func TestMissingCredentialsAndModelFailFast(t *testing.T) {
	t.Setenv("GEMINI_API_KEY", "")
	t.Setenv("GEMINI_TTS_MODEL", "")
	t.Setenv("ELEVENLABS_API_KEY", "")
	t.Setenv("ELEVENLABS_MODEL", "")
	t.Setenv("OPENAI_API_KEY", "")
	t.Setenv("OPENAI_TTS_MODEL", "")
	t.Setenv("OPENAI_BASE_URL", "")
	t.Setenv("REEL_CONFIG_PATH", filepath.Join(t.TempDir(), "nonexistent.yaml"))

	cases := []struct {
		name    string
		voice   scene.Voice
		env     map[string]string
		wantErr string
	}{
		{
			name:    "gemini missing key",
			voice:   scene.Voice{Provider: "gemini", Voice: "Kore", Model: "m"},
			wantErr: "GEMINI_API_KEY",
		},
		{
			name:    "gemini missing model",
			voice:   scene.Voice{Provider: "gemini", Voice: "Kore"},
			env:     map[string]string{"GEMINI_API_KEY": "k"},
			wantErr: "GEMINI_TTS_MODEL",
		},
		{
			name:    "elevenlabs missing key",
			voice:   scene.Voice{Provider: "elevenlabs", Voice: "v", Model: "m"},
			wantErr: "ELEVENLABS_API_KEY",
		},
		{
			name:    "elevenlabs missing model",
			voice:   scene.Voice{Provider: "elevenlabs", Voice: "v"},
			env:     map[string]string{"ELEVENLABS_API_KEY": "k"},
			wantErr: "ELEVENLABS_MODEL",
		},
		{
			name:    "openai missing key on default endpoint",
			voice:   scene.Voice{Provider: "openai", Voice: "alloy", Model: "m"},
			wantErr: "OPENAI_API_KEY",
		},
		{
			name:    "openai missing model",
			voice:   scene.Voice{Provider: "openai", Voice: "alloy"},
			env:     map[string]string{"OPENAI_API_KEY": "k"},
			wantErr: "OPENAI_TTS_MODEL",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := NewSynthesizer(tc.voice, Env{dotenv: tc.env}, WithCacheDir(t.TempDir()))
			if err == nil || !strings.Contains(err.Error(), tc.wantErr) {
				t.Fatalf("expected error containing %q, got %v", tc.wantErr, err)
			}
		})
	}
}

func TestLoadDotEnv(t *testing.T) {
	dir := t.TempDir()
	cfgPath := filepath.Join(t.TempDir(), "config.yaml")
	if err := config.Save(cfgPath, &config.Config{
		Providers: map[string]config.ProviderConfig{
			"gemini": {
				APIKey: "from-config",
				Model:  "gemini-from-config",
			},
			"openai": {
				Model:   "openai-from-config",
				BaseURL: "http://127.0.0.1:8880/v1",
			},
		},
	}); err != nil {
		t.Fatal(err)
	}
	t.Setenv("REEL_CONFIG_PATH", cfgPath)

	content := "# comment\nGEMINI_API_KEY=\"secret-val\"\nexport OPENAI_TTS_MODEL='gpt-test'\n"
	if err := os.WriteFile(filepath.Join(dir, ".env"), []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("GEMINI_API_KEY", "from-process")
	t.Setenv("GEMINI_TTS_MODEL", "")
	t.Setenv("OPENAI_TTS_MODEL", "")
	t.Setenv("OPENAI_BASE_URL", "")

	env, err := LoadEnv(dir)
	if err != nil {
		t.Fatalf("LoadEnv failed: %v", err)
	}
	if got := env.Get("GEMINI_API_KEY"); got != "from-process" {
		t.Fatalf("expected process env precedence, got %q", got)
	}
	if src := env.Source("GEMINI_API_KEY"); src != "env" {
		t.Fatalf("expected source env, got %q", src)
	}
	if got := env.Get("OPENAI_TTS_MODEL"); got != "gpt-test" {
		t.Fatalf("expected dotenv value over config.yaml, got %q", got)
	}
	if src := env.Source("OPENAI_TTS_MODEL"); src != ".env" {
		t.Fatalf("expected source .env, got %q", src)
	}
	if got := env.Get("GEMINI_TTS_MODEL"); got != "gemini-from-config" {
		t.Fatalf("expected config.yaml model, got %q", got)
	}
	if src := env.Source("GEMINI_TTS_MODEL"); src != cfgPath {
		t.Fatalf("expected source %q, got %q", cfgPath, src)
	}
	if got := env.Get("OPENAI_BASE_URL"); got != "http://127.0.0.1:8880/v1" {
		t.Fatalf("expected config.yaml base_url, got %q", got)
	}
	if src := env.Source("MISSING_KEY"); src != "" {
		t.Fatalf("expected empty source for missing key, got %q", src)
	}
}

func TestOpenAIBaseURLFromConfig(t *testing.T) {
	pcmBytes := makeTestPCM(2400)
	var gotPath, gotAuth string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotPath = r.URL.Path
		gotAuth = r.Header.Get("Authorization")
		_, _ = w.Write(pcmBytes)
	}))
	defer srv.Close()

	cfgPath := filepath.Join(t.TempDir(), "config.yaml")
	if err := config.Save(cfgPath, &config.Config{
		Providers: map[string]config.ProviderConfig{
			"openai": {
				Model:   "kokoro",
				BaseURL: srv.URL + "/v1",
			},
		},
	}); err != nil {
		t.Fatal(err)
	}
	t.Setenv("REEL_CONFIG_PATH", cfgPath)
	t.Setenv("OPENAI_API_KEY", "")
	t.Setenv("OPENAI_TTS_MODEL", "")
	t.Setenv("OPENAI_BASE_URL", "")

	env, err := LoadEnv(t.TempDir())
	if err != nil {
		t.Fatalf("LoadEnv failed: %v", err)
	}
	s, err := NewSynthesizer(scene.Voice{Provider: "openai", Voice: "af_heart"}, env, WithCacheDir(t.TempDir()))
	if err != nil {
		t.Fatalf("NewSynthesizer failed: %v", err)
	}
	if _, err := s.Synthesize(context.Background(), "Hello from local config."); err != nil {
		t.Fatalf("Synthesize failed: %v", err)
	}
	if gotPath != "/v1/audio/speech" {
		t.Fatalf("unexpected path: %q", gotPath)
	}
	if gotAuth != "" {
		t.Fatalf("expected empty auth header, got %q", gotAuth)
	}
}

func TestEveryProviderHasInit(t *testing.T) {
	if len(inits) != len(provider.All) {
		t.Fatalf("inits has %d providers, provider.All has %d", len(inits), len(provider.All))
	}
	for _, spec := range provider.All {
		if inits[spec.Name] == nil {
			t.Errorf("no init for provider %q", spec.Name)
		}
	}
}
