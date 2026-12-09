package tts

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"mime"
	"net/http"
	"net/url"
	"strconv"
	"strings"
)

const defaultGeminiBaseURL = "https://generativelanguage.googleapis.com"

type geminiProvider struct {
	apiKey  string
	baseURL string
	client  *http.Client
}

type geminiRequest struct {
	Contents         []geminiContent        `json:"contents"`
	GenerationConfig geminiGenerationConfig `json:"generationConfig"`
}

type geminiContent struct {
	Parts []geminiPart `json:"parts"`
}

type geminiSpeechMetadata struct {
	Style string `json:"style,omitempty"`
}

type geminiPart struct {
	Text           string                `json:"text"`
	SpeechMetadata *geminiSpeechMetadata `json:"speechMetadata,omitempty"`
}

type geminiGenerationConfig struct {
	ResponseModalities []string           `json:"responseModalities"`
	SpeechConfig       geminiSpeechConfig `json:"speechConfig"`
}

type geminiSpeechConfig struct {
	VoiceConfig geminiVoiceConfig `json:"voiceConfig"`
}

type geminiVoiceConfig struct {
	PrebuiltVoiceConfig geminiPrebuiltVoice `json:"prebuiltVoiceConfig"`
}

type geminiPrebuiltVoice struct {
	VoiceName string `json:"voiceName"`
}

type geminiResponse struct {
	Candidates []struct {
		Content struct {
			Parts []struct {
				InlineData *struct {
					MimeType string `json:"mimeType"`
					Data     string `json:"data"`
				} `json:"inlineData"`
			} `json:"parts"`
		} `json:"content"`
	} `json:"candidates"`
}

func (p *geminiProvider) Synthesize(ctx context.Context, req Request) (PCM, error) {
	part := geminiPart{Text: req.Text}
	if req.Style != "" {
		part.SpeechMetadata = &geminiSpeechMetadata{Style: req.Style}
	}

	body, err := json.Marshal(geminiRequest{
		Contents: []geminiContent{{Parts: []geminiPart{part}}},
		GenerationConfig: geminiGenerationConfig{
			ResponseModalities: []string{"AUDIO"},
			SpeechConfig: geminiSpeechConfig{
				VoiceConfig: geminiVoiceConfig{
					PrebuiltVoiceConfig: geminiPrebuiltVoice{VoiceName: req.Voice},
				},
			},
		},
	})
	if err != nil {
		return PCM{}, err
	}

	endpoint := fmt.Sprintf("%s/v1beta/models/%s:generateContent", p.baseURL, url.PathEscape(req.Model))
	httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(body))
	if err != nil {
		return PCM{}, err
	}
	httpReq.Header.Set("Content-Type", "application/json")
	httpReq.Header.Set("x-goog-api-key", p.apiKey)

	resp, err := p.client.Do(httpReq)
	if err != nil {
		return PCM{}, fmt.Errorf("gemini TTS request failed: %w", err)
	}
	defer resp.Body.Close()

	respBody, err := io.ReadAll(resp.Body)
	if err != nil {
		return PCM{}, fmt.Errorf("read gemini TTS response: %w", err)
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return PCM{}, fmt.Errorf("gemini TTS HTTP %d: %s", resp.StatusCode, truncateBody(respBody))
	}

	var parsed geminiResponse
	if err := json.Unmarshal(respBody, &parsed); err != nil {
		return PCM{}, fmt.Errorf("decode gemini TTS response: %w", err)
	}

	for _, cand := range parsed.Candidates {
		for _, p := range cand.Content.Parts {
			if p.InlineData == nil || p.InlineData.Data == "" {
				continue
			}
			raw, err := base64.StdEncoding.DecodeString(p.InlineData.Data)
			if err != nil {
				return PCM{}, fmt.Errorf("decode gemini audio base64: %w", err)
			}
			return decodeGeminiAudio(p.InlineData.MimeType, raw)
		}
	}
	return PCM{}, fmt.Errorf("gemini TTS response contained no audio data")
}

func decodeGeminiAudio(mimeType string, raw []byte) (PCM, error) {
	mediaType, params, err := mime.ParseMediaType(mimeType)
	if err != nil {
		return PCM{}, fmt.Errorf("invalid gemini audio mimeType %q: %w", mimeType, err)
	}
	switch mediaType {
	case "audio/wav", "audio/x-wav":
		pcm, err := DecodeWAV(raw)
		if err != nil {
			return PCM{}, fmt.Errorf("decode gemini WAV audio: %w", err)
		}
		return pcm, nil
	case "audio/l16", "audio/pcm":
		rate, err := strconv.Atoi(params["rate"])
		if err != nil || rate <= 0 {
			return PCM{}, fmt.Errorf("gemini %s audio missing valid rate parameter in %q", mediaType, mimeType)
		}
		return PCM{SampleRate: rate, Channels: 1, Data: raw}, nil
	default:
		return PCM{}, fmt.Errorf("unsupported gemini audio mimeType %q", mimeType)
	}
}

func truncateBody(b []byte) string {
	s := strings.TrimSpace(string(b))
	if len(s) > 400 {
		return s[:400] + "..."
	}
	return s
}
