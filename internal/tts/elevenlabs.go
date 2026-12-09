package tts

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
)

const defaultElevenLabsBaseURL = "https://api.elevenlabs.io"

type elevenlabsProvider struct {
	apiKey  string
	baseURL string
	client  *http.Client
}

type elevenlabsRequest struct {
	Text    string `json:"text"`
	ModelID string `json:"model_id"`
}

func (p *elevenlabsProvider) Synthesize(ctx context.Context, req Request) (PCM, error) {
	body, err := json.Marshal(elevenlabsRequest{
		Text:    req.Text,
		ModelID: req.Model,
	})
	if err != nil {
		return PCM{}, err
	}

	endpoint := fmt.Sprintf("%s/v1/text-to-speech/%s?output_format=pcm_24000", p.baseURL, url.PathEscape(req.Voice))
	httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(body))
	if err != nil {
		return PCM{}, err
	}
	httpReq.Header.Set("Content-Type", "application/json")
	httpReq.Header.Set("Accept", "audio/pcm")
	httpReq.Header.Set("xi-api-key", p.apiKey)

	resp, err := p.client.Do(httpReq)
	if err != nil {
		return PCM{}, fmt.Errorf("elevenlabs TTS request failed: %w", err)
	}
	defer resp.Body.Close()

	respBody, err := io.ReadAll(resp.Body)
	if err != nil {
		return PCM{}, fmt.Errorf("read elevenlabs TTS response: %w", err)
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return PCM{}, fmt.Errorf("elevenlabs TTS HTTP %d: %s", resp.StatusCode, truncateBody(respBody))
	}
	return PCM{SampleRate: 24000, Channels: 1, Data: respBody}, nil
}
