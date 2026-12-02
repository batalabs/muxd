// Copyright (c) 2026 muxd.sh by Bata Labs
// SPDX-License-Identifier: MIT

package provider

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"

	"github.com/batalabs/muxd/internal/domain"
)

var zaiAPIBaseURL = "https://api.z.ai/api/paas/v4"

const (
	// ZAIBaseURLDefault is Z.ai's pay-as-you-go API.
	ZAIBaseURLDefault = "https://api.z.ai/api/paas/v4"
	// ZAIBaseURLCoding is Z.ai's GLM Coding Plan (subscription) API.
	ZAIBaseURLCoding = "https://api.z.ai/api/coding/paas/v4"
)

// setZAIBaseURL overrides the base URL (used in tests).
func setZAIBaseURL(url string) { zaiAPIBaseURL = url }

// SetZAICodingPlan switches the Z.AI API endpoint between the regular
// pay-per-token API and the subscription-based Coding Plan API.
func SetZAICodingPlan(enabled bool) {
	if enabled {
		zaiAPIBaseURL = ZAIBaseURLCoding
	} else {
		zaiAPIBaseURL = ZAIBaseURLDefault
	}
}

// ZAIProvider implements Provider for Z.AI's chat API.
// It uses OpenAI-compatible request/stream formats.
type ZAIProvider struct {
	// BaseURL overrides the process-wide endpoint chosen by SetZAICodingPlan,
	// for callers such as the shared Hub that serve both plans at once.
	BaseURL string
}

// baseURL returns the endpoint this provider sends requests to.
func (p *ZAIProvider) baseURL() string {
	if p != nil && p.BaseURL != "" {
		return p.BaseURL
	}
	return zaiAPIBaseURL
}

// Name returns "zai".
func (p *ZAIProvider) Name() string { return "zai" }

// FetchModels retrieves the list of models from Z.AI.
func (p *ZAIProvider) FetchModels(apiKey string) ([]domain.APIModelInfo, error) {
	httpReq, err := http.NewRequest(http.MethodGet, p.baseURL()+"/models", nil)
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
		Data []domain.APIModelInfo `json:"data"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&listResp); err != nil {
		return nil, fmt.Errorf("decoding response: %w", err)
	}
	return listResp.Data, nil
}

// StreamMessage sends a streaming chat completion request to Z.AI.
func (p *ZAIProvider) StreamMessage(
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
		Model:         modelID,
		Messages:      msgs,
		Stream:        true,
		Tools:         toOpenAITools(tools),
		StreamOptions: streamOpts,
	}

	body, err := json.Marshal(reqBody)
	if err != nil {
		return nil, "", Usage{}, fmt.Errorf("marshaling request: %w", err)
	}

	httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost, p.baseURL()+"/chat/completions", bytes.NewReader(body))
	if err != nil {
		return nil, "", Usage{}, fmt.Errorf("creating request: %w", err)
	}
	httpReq.Header.Set("Content-Type", "application/json")
	httpReq.Header.Set("Authorization", "Bearer "+apiKey)
	httpReq.Header.Set("Accept-Encoding", "identity")

	resp, err := streamHTTPClient.Do(httpReq)
	if err != nil {
		return nil, "", Usage{}, requestError(ctx, "zai", modelID, err)
	}
	defer resp.Body.Close()

	if resp.StatusCode >= 400 {
		return nil, "", Usage{}, httpErrorResponse("zai", modelID, resp, history)
	}

	tr := newTimeoutReader(resp.Body)
	defer func() { _ = tr.Close() }()
	return parseOpenAISSE(tr, onDelta, onThinking)
}
