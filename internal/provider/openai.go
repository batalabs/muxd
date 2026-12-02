// Copyright (c) 2026 muxd.sh by Bata Labs
// SPDX-License-Identifier: MIT

package provider

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"sync"

	"github.com/batalabs/muxd/internal/domain"
)

// ---------------------------------------------------------------------------
// OpenAIProvider -implements Provider for the OpenAI API
// ---------------------------------------------------------------------------

// OpenAIProvider implements Provider for the OpenAI API.
// BaseURL overrides the default API endpoint; when empty, https://api.openai.com is used.
type OpenAIProvider struct {
	BaseURL         string
	reasoningEffort string
	mu              sync.Mutex
}

// SetReasoningEffort overrides the reasoning_effort sent for reasoning-capable
// models. Empty string means auto-detect (high for o3*/o4*/gpt-5*).
func (p *OpenAIProvider) SetReasoningEffort(effort string) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.reasoningEffort = effort
}

// supportsReasoningEffort reports whether a model accepts reasoning_effort.
func supportsReasoningEffort(modelID string) bool {
	lower := strings.ToLower(modelID)
	return strings.HasPrefix(lower, "o3") ||
		strings.HasPrefix(lower, "o4") ||
		strings.HasPrefix(lower, "gpt-5")
}

// resolveReasoningEffort picks the effort string for this call.
// Explicit override > auto-detect (high for reasoning models) > "" (none).
func (p *OpenAIProvider) resolveReasoningEffort(modelID string) string {
	p.mu.Lock()
	override := p.reasoningEffort
	p.mu.Unlock()
	if override != "" {
		return override
	}
	if supportsReasoningEffort(modelID) {
		return "high"
	}
	return ""
}

// Name returns "openai".
func (p *OpenAIProvider) Name() string { return "openai" }

// ---------------------------------------------------------------------------
// FetchModels
// ---------------------------------------------------------------------------

// FetchModels retrieves the list of available models from the OpenAI API.
func (p *OpenAIProvider) FetchModels(apiKey string) ([]domain.APIModelInfo, error) {
	httpReq, err := http.NewRequest(http.MethodGet, "https://api.openai.com/v1/models", nil)
	if err != nil {
		return nil, err
	}
	httpReq.Header.Set("Authorization", "Bearer "+apiKey)

	resp, err := fetchModelsClient.Do(httpReq)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()

	if resp.StatusCode >= 400 {
		raw := readErrorBody(resp.Body)
		return nil, fmt.Errorf("HTTP %d: %s", resp.StatusCode, string(raw))
	}

	var listResp struct {
		Data []struct {
			ID      string `json:"id"`
			Object  string `json:"object"`
			OwnedBy string `json:"owned_by"`
		} `json:"data"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&listResp); err != nil {
		return nil, fmt.Errorf("decoding response: %w", err)
	}

	var models []domain.APIModelInfo
	for _, m := range listResp.Data {
		if isOpenAIChatModel(m.ID) {
			models = append(models, domain.APIModelInfo{
				ID:          m.ID,
				DisplayName: m.ID,
			})
		}
	}
	return models, nil
}

// isOpenAIChatModel returns true for model IDs that are chat-capable.
func isOpenAIChatModel(id string) bool {
	lower := strings.ToLower(id)
	prefixes := []string{"gpt-4", "gpt-3.5", "o1", "o3", "o4"}
	for _, prefix := range prefixes {
		if strings.HasPrefix(lower, prefix) {
			return true
		}
	}
	return false
}

// historyHasImages reports whether any message in the history contains image blocks.
func historyHasImages(history []domain.TranscriptMessage) bool {
	for _, m := range history {
		for _, b := range m.Blocks {
			if b.Type == "image" {
				return true
			}
		}
	}
	return false
}

// ---------------------------------------------------------------------------
// StreamMessage
// ---------------------------------------------------------------------------

// StreamMessage sends a message to the OpenAI API with streaming.
func (p *OpenAIProvider) StreamMessage(
	ctx context.Context,
	apiKey, modelID string,
	history []domain.TranscriptMessage,
	tools []ToolSpec,
	system string,
	callbacks StreamCallbacks,
) ([]domain.ContentBlock, string, Usage, error) {
	onDelta := callbacks.OnText
	onThinking := callbacks.OnThinking
	msgs := buildOpenAIMessages(history, system)

	streamOpts := &struct {
		IncludeUsage bool `json:"include_usage"`
	}{IncludeUsage: true}

	reqBody := openaiRequest{
		Model:           modelID,
		Messages:        msgs,
		Stream:          true,
		Tools:           toOpenAITools(tools),
		StreamOptions:   streamOpts,
		ReasoningEffort: p.resolveReasoningEffort(modelID),
	}

	body, err := json.Marshal(reqBody)
	if err != nil {
		return nil, "", Usage{}, fmt.Errorf("marshaling request: %w", err)
	}

	baseURL := p.BaseURL
	if baseURL == "" {
		baseURL = "https://api.openai.com"
	}
	endpoint := baseURL + "/v1/chat/completions"

	httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(body))
	if err != nil {
		return nil, "", Usage{}, fmt.Errorf("creating request: %w", err)
	}
	httpReq.Header.Set("Content-Type", "application/json")
	httpReq.Header.Set("Authorization", "Bearer "+apiKey)

	// Prevent proxies from injecting compression on the SSE stream.
	httpReq.Header.Set("Accept-Encoding", "identity")

	resp, err := streamHTTPClient.Do(httpReq)
	if err != nil {
		return nil, "", Usage{}, requestError(ctx, "openai", modelID, err)
	}
	defer resp.Body.Close()

	if resp.StatusCode >= 400 {
		return nil, "", Usage{}, httpErrorResponse("openai", modelID, resp, history)
	}

	tr := newTimeoutReader(resp.Body)
	defer func() { _ = tr.Close() }()
	return parseOpenAISSE(tr, onDelta, onThinking)
}
