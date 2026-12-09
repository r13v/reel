package tts

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"fmt"
	"math"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"github.com/r13v/reel/internal/scene"
)

// PCM holds raw signed 16-bit little-endian interleaved PCM audio.
type PCM struct {
	SampleRate int
	Channels   int
	Data       []byte
}

// Duration returns the exact audio duration.
func (p PCM) Duration() time.Duration {
	if p.SampleRate <= 0 || p.Channels <= 0 {
		return 0
	}
	bytesPerSec := float64(p.SampleRate * p.Channels * 2)
	return time.Duration(float64(len(p.Data)) / bytesPerSec * float64(time.Second))
}

// Validate checks that PCM parameters and sample alignment are valid.
func (p PCM) Validate() error {
	if p.SampleRate <= 0 {
		return fmt.Errorf("invalid PCM sample rate: %d", p.SampleRate)
	}
	if p.Channels <= 0 {
		return fmt.Errorf("invalid PCM channel count: %d", p.Channels)
	}
	if len(p.Data) == 0 {
		return errors.New("empty PCM audio data")
	}
	frameBytes := p.Channels * 2
	if len(p.Data)%frameBytes != 0 {
		return fmt.Errorf("PCM byte length %d is not a multiple of frame size %d", len(p.Data), frameBytes)
	}
	return nil
}

// Request is the uniform input for every TTS provider.
type Request struct {
	Text  string
	Voice string
	Model string
	Style string
}

// Provider synthesizes a single narration line to raw 16-bit LE PCM.
type Provider interface {
	Synthesize(ctx context.Context, req Request) (PCM, error)
}

// Result is returned by Synthesizer.Synthesize with cache metadata.
type Result struct {
	PCM       PCM
	CachePath string
	Cached    bool
}

// Synthesizer resolves a configured TTS provider and caches WAV outputs by content hash.
type Synthesizer struct {
	providerName string
	voice        string
	model        string
	style        string
	baseURL      string
	cacheDir     string
	provider     Provider
}

// Option customizes Synthesizer construction (primarily for tests).
type Option func(*synthConfig)

type synthConfig struct {
	cacheDir string
	endpoint string
}

// WithCacheDir overrides the default UserCacheDir/reel/tts directory.
func WithCacheDir(dir string) Option {
	return func(c *synthConfig) { c.cacheDir = dir }
}

// WithEndpoint overrides the API base URL for testing provider implementations.
func WithEndpoint(url string) Option {
	return func(c *synthConfig) { c.endpoint = strings.TrimRight(url, "/") }
}

// NewSynthesizer builds and validates a TTS synthesizer from scene voice config and env.
// Missing credentials or model IDs fail immediately.
func NewSynthesizer(cfg scene.Voice, env Env, opts ...Option) (*Synthesizer, error) {
	var sc synthConfig
	for _, opt := range opts {
		opt(&sc)
	}
	httpClient := &http.Client{Timeout: 90 * time.Second}

	cacheDir := sc.cacheDir
	if cacheDir == "" {
		dir, err := os.UserCacheDir()
		if err != nil {
			return nil, fmt.Errorf("resolve user cache dir: %w", err)
		}
		cacheDir = filepath.Join(dir, "reel", "tts")
	}

	s := &Synthesizer{
		providerName: cfg.Provider,
		voice:        cfg.Voice,
		model:        cfg.Model,
		style:        cfg.Style,
		baseURL:      strings.TrimRight(cfg.BaseURL, "/"),
		cacheDir:     cacheDir,
	}

	var err error
	switch cfg.Provider {
	case "say":
		if runtime.GOOS != "darwin" {
			return nil, errors.New("say TTS provider is macOS-only (on Linux use espeak, gemini, openai, or elevenlabs)")
		}
		s.provider = &sayProvider{}
	case "espeak":
		bin, lookErr := exec.LookPath("espeak-ng")
		if lookErr != nil {
			return nil, fmt.Errorf("espeak TTS requires espeak-ng in PATH: %w", lookErr)
		}
		s.provider = &espeakProvider{bin: bin}
	case "gemini":
		err = initGeminiSynthesizer(s, env, sc.endpoint, httpClient)
	case "elevenlabs":
		err = initElevenLabsSynthesizer(s, env, sc.endpoint, httpClient)
	case "openai":
		err = initOpenAISynthesizer(s, env, sc.endpoint, httpClient)
	default:
		return nil, fmt.Errorf("unsupported TTS provider %q", cfg.Provider)
	}
	if err != nil {
		return nil, err
	}
	return s, nil
}

func initGeminiSynthesizer(s *Synthesizer, env Env, endpoint string, client *http.Client) error {
	apiKey := env.Get("GEMINI_API_KEY")
	if apiKey == "" {
		return errors.New("gemini TTS requires GEMINI_API_KEY (run: reel config set gemini, or set in env/.env)")
	}
	if s.model == "" {
		s.model = env.Get("GEMINI_TTS_MODEL")
	}
	if s.model == "" {
		return errors.New("gemini TTS requires voice.model in scene YAML, GEMINI_TTS_MODEL, or reel config set gemini")
	}
	if s.voice == "" {
		return errors.New("gemini TTS requires voice.voice in scene YAML")
	}
	if endpoint == "" {
		endpoint = defaultGeminiBaseURL
	}
	s.provider = &geminiProvider{apiKey: apiKey, baseURL: endpoint, client: client}
	return nil
}

func initElevenLabsSynthesizer(s *Synthesizer, env Env, endpoint string, client *http.Client) error {
	apiKey := env.Get("ELEVENLABS_API_KEY")
	if apiKey == "" {
		return errors.New("elevenlabs TTS requires ELEVENLABS_API_KEY (run: reel config set elevenlabs, or set in env/.env)")
	}
	if s.model == "" {
		s.model = env.Get("ELEVENLABS_MODEL")
	}
	if s.model == "" {
		return errors.New("elevenlabs TTS requires voice.model in scene YAML, ELEVENLABS_MODEL, or reel config set elevenlabs")
	}
	if s.voice == "" {
		return errors.New("elevenlabs TTS requires voice.voice (voice ID) in scene YAML")
	}
	if endpoint == "" {
		endpoint = defaultElevenLabsBaseURL
	}
	s.provider = &elevenlabsProvider{apiKey: apiKey, baseURL: endpoint, client: client}
	return nil
}

func initOpenAISynthesizer(s *Synthesizer, env Env, endpoint string, client *http.Client) error {
	baseURL := s.baseURL
	if baseURL == "" {
		baseURL = strings.TrimRight(env.Get("OPENAI_BASE_URL"), "/")
	}
	if endpoint != "" {
		baseURL = endpoint
	}
	apiKey := env.Get("OPENAI_API_KEY")
	if baseURL == "" {
		baseURL = defaultOpenAIBaseURL
		if apiKey == "" {
			return errors.New("openai TTS requires OPENAI_API_KEY (run: reel config set openai, or set a custom baseUrl)")
		}
	}
	if s.model == "" {
		s.model = env.Get("OPENAI_TTS_MODEL")
	}
	if s.model == "" {
		return errors.New("openai TTS requires voice.model in scene YAML, OPENAI_TTS_MODEL, or reel config set openai")
	}
	if s.voice == "" {
		return errors.New("openai TTS requires voice.voice in scene YAML")
	}
	s.baseURL = baseURL
	s.provider = &openaiProvider{apiKey: apiKey, baseURL: baseURL, client: client}
	return nil
}

// CacheKey returns the deterministic content hash for a narration line.
func (s *Synthesizer) CacheKey(text string) string {
	h := sha256.New()
	for _, part := range []string{"tts-v2", s.providerName, s.model, s.baseURL, s.voice, s.style, text} {
		h.Write([]byte(part))
		h.Write([]byte{0})
	}
	return hex.EncodeToString(h.Sum(nil))
}

// Synthesize returns PCM audio for text, reading from or populating the content-hash WAV cache.
func (s *Synthesizer) Synthesize(ctx context.Context, text string) (Result, error) {
	if strings.TrimSpace(text) == "" {
		return Result{}, errors.New("TTS text must not be empty")
	}

	key := s.CacheKey(text)
	cachePath := filepath.Join(s.cacheDir, key+".wav")

	if raw, err := os.ReadFile(cachePath); err == nil {
		pcm, err := DecodeWAV(raw)
		if err != nil {
			return Result{}, fmt.Errorf("corrupt cached TTS file %s: %w", cachePath, err)
		}
		return Result{PCM: pcm, CachePath: cachePath, Cached: true}, nil
	} else if !errors.Is(err, os.ErrNotExist) {
		return Result{}, fmt.Errorf("read TTS cache %s: %w", cachePath, err)
	}

	pcm, err := s.provider.Synthesize(ctx, Request{
		Text:  text,
		Voice: s.voice,
		Model: s.model,
		Style: s.style,
	})
	if err != nil {
		return Result{}, err
	}
	if err := pcm.Validate(); err != nil {
		return Result{}, fmt.Errorf("invalid audio from %s provider: %w", s.providerName, err)
	}

	wavBytes, err := EncodeWAV(pcm)
	if err != nil {
		return Result{}, err
	}
	if err := writeFileAtomic(cachePath, wavBytes, 0o644); err != nil {
		return Result{}, fmt.Errorf("write TTS cache %s: %w", cachePath, err)
	}
	return Result{PCM: pcm, CachePath: cachePath, Cached: false}, nil
}

// EncodeWAV encodes 16-bit little-endian PCM as a standard RIFF/WAVE file.
func EncodeWAV(p PCM) ([]byte, error) {
	if err := p.Validate(); err != nil {
		return nil, err
	}
	if len(p.Data) > math.MaxUint32-36 {
		return nil, fmt.Errorf("PCM payload too large for WAV: %d bytes", len(p.Data))
	}
	if p.Channels <= 0 || p.Channels > math.MaxUint16/2 || p.SampleRate <= 0 || p.SampleRate > math.MaxUint32/(p.Channels*2) {
		return nil, fmt.Errorf("PCM format overflows WAV header: rate=%d channels=%d", p.SampleRate, p.Channels)
	}
	dataSize := uint32(len(p.Data)) //nolint:gosec // G115: len(p.Data) is non-negative and bounded <= math.MaxUint32-36 above
	channels := uint16(p.Channels)
	sampleRate := uint32(p.SampleRate) //nolint:gosec // G115: p.SampleRate is verified > 0 and <= math.MaxUint32/(p.Channels*2) above
	blockAlign := channels * 2
	byteRate := sampleRate * uint32(blockAlign)

	var buf bytes.Buffer
	buf.Grow(44 + len(p.Data))
	buf.WriteString("RIFF")
	_ = binary.Write(&buf, binary.LittleEndian, 36+dataSize)
	buf.WriteString("WAVE")

	buf.WriteString("fmt ")
	_ = binary.Write(&buf, binary.LittleEndian, uint32(16))
	_ = binary.Write(&buf, binary.LittleEndian, uint16(1)) // PCM
	_ = binary.Write(&buf, binary.LittleEndian, channels)
	_ = binary.Write(&buf, binary.LittleEndian, sampleRate)
	_ = binary.Write(&buf, binary.LittleEndian, byteRate)
	_ = binary.Write(&buf, binary.LittleEndian, blockAlign)
	_ = binary.Write(&buf, binary.LittleEndian, uint16(16)) // bits per sample

	buf.WriteString("data")
	_ = binary.Write(&buf, binary.LittleEndian, dataSize)
	buf.Write(p.Data)
	return buf.Bytes(), nil
}

// DecodeWAV parses a RIFF/WAVE file containing 16-bit signed little-endian PCM.
func DecodeWAV(raw []byte) (PCM, error) {
	if len(raw) < 12 || string(raw[0:4]) != "RIFF" || string(raw[8:12]) != "WAVE" {
		return PCM{}, errors.New("not a RIFF WAVE file")
	}

	var (
		hasFmt     bool
		hasData    bool
		channels   int
		sampleRate int
		data       []byte
	)

	offset := 12
	for offset+8 <= len(raw) {
		chunkID := string(raw[offset : offset+4])
		chunkSize := int(binary.LittleEndian.Uint32(raw[offset+4 : offset+8]))
		offset += 8
		if chunkSize < 0 || offset+chunkSize > len(raw) {
			return PCM{}, fmt.Errorf("truncated WAV chunk %q", chunkID)
		}
		chunk := raw[offset : offset+chunkSize]
		offset += chunkSize
		if chunkSize%2 == 1 && offset < len(raw) {
			offset++ // pad byte
		}

		switch chunkID {
		case "fmt ":
			if len(chunk) < 16 {
				return PCM{}, errors.New("invalid WAV fmt chunk")
			}
			audioFormat := binary.LittleEndian.Uint16(chunk[0:2])
			if audioFormat != 1 {
				return PCM{}, fmt.Errorf("unsupported WAV audio format %d (expected PCM=1)", audioFormat)
			}
			channels = int(binary.LittleEndian.Uint16(chunk[2:4]))
			sampleRate = int(binary.LittleEndian.Uint32(chunk[4:8]))
			bitsPerSample := binary.LittleEndian.Uint16(chunk[14:16])
			if bitsPerSample != 16 {
				return PCM{}, fmt.Errorf("unsupported WAV bit depth %d (expected 16)", bitsPerSample)
			}
			hasFmt = true
		case "data":
			data = append([]byte(nil), chunk...)
			hasData = true
		}
	}

	if !hasFmt || !hasData {
		return PCM{}, errors.New("WAV file missing fmt or data chunk")
	}
	pcm := PCM{SampleRate: sampleRate, Channels: channels, Data: data}
	if err := pcm.Validate(); err != nil {
		return PCM{}, err
	}
	return pcm, nil
}

func writeFileAtomic(path string, data []byte, mode os.FileMode) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o750); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, ".tts-*.tmp")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	cleanup := true
	defer func() {
		if cleanup {
			_ = os.Remove(tmpName)
		}
	}()
	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Chmod(mode); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Rename(tmpName, path); err != nil {
		return err
	}
	cleanup = false
	return nil
}
