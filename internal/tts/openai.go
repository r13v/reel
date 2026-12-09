package tts

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
)

const defaultOpenAIBaseURL = "https://api.openai.com/v1"

type openaiProvider struct {
	apiKey  string
	baseURL string
	client  *http.Client
}

type openaiRequest struct {
	Model          string `json:"model"`
	Voice          string `json:"voice"`
	Input          string `json:"input"`
	ResponseFormat string `json:"response_format"`
	Instructions   string `json:"instructions,omitempty"`
}

func (p *openaiProvider) Synthesize(ctx context.Context, req Request) (PCM, error) {
	body, err := json.Marshal(openaiRequest{
		Model:          req.Model,
		Voice:          req.Voice,
		Input:          req.Text,
		ResponseFormat: "pcm",
		Instructions:   req.Style,
	})
	if err != nil {
		return PCM{}, err
	}

	endpoint := p.baseURL + "/audio/speech"
	httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(body))
	if err != nil {
		return PCM{}, err
	}
	httpReq.Header.Set("Content-Type", "application/json")
	if p.apiKey != "" {
		httpReq.Header.Set("Authorization", "Bearer "+p.apiKey)
	}

	resp, err := p.client.Do(httpReq)
	if err != nil {
		return PCM{}, fmt.Errorf("openai TTS request failed: %w", err)
	}
	defer resp.Body.Close()

	respBody, err := io.ReadAll(resp.Body)
	if err != nil {
		return PCM{}, fmt.Errorf("read openai TTS response: %w", err)
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return PCM{}, fmt.Errorf("openai TTS HTTP %d: %s", resp.StatusCode, truncateBody(respBody))
	}
	return PCM{SampleRate: 24000, Channels: 1, Data: respBody}, nil
}
