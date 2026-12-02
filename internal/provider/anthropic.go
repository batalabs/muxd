// Copyright (c) 2026 muxd.sh by Bata Labs
// SPDX-License-Identifier: MIT

package provider

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/batalabs/muxd/internal/domain"
)

const (
	tlsHandshakeTimeout   = 30 * time.Second
	responseHeaderTimeout = 2 * time.Minute
	idleConnTimeout       = 90 * time.Second
	fetchModelsTimeout    = 15 * time.Second
)

// streamHTTPClient is shared across all streaming API calls (Anthropic + OpenAI).
// A single shared Transport reuses connections and avoids ephemeral port
// exhaustion on Windows. DisableCompression prevents gzip-over-chunked
// encoding failures. TLSNextProto is left nil so Go auto-negotiates HTTP/2,
// which uses its own binary framing instead of chunked transfer encoding,
// avoiding Go 1.25+'s strict bare-LF rejection (CVE-2025-22871).
var streamHTTPClient = &http.Client{
	CheckRedirect: func(_ *http.Request, _ []*http.Request) error { return http.ErrUseLastResponse },
	Transport: &http.Transport{
		TLSHandshakeTimeout:   tlsHandshakeTimeout,
		ResponseHeaderTimeout: responseHeaderTimeout,
		IdleConnTimeout:       idleConnTimeout,
		DisableCompression:    true,
		ForceAttemptHTTP2:     true,
		MaxIdleConnsPerHost:   4,
	},
}

// fetchModelsClient lists models. Its overall timeout keeps a stalled
// endpoint from hanging the caller.
var fetchModelsClient = &http.Client{Timeout: fetchModelsTimeout}

// CloseIdleConnections drops all idle connections from the shared HTTP
// transport. Call before retrying after a stream error so the next attempt
// gets a fresh TCP/TLS connection instead of reusing a stale pooled one.
// (Go's Transport auto-retries stale connections only for idempotent methods;
// our POST requests don't benefit from that.)
func CloseIdleConnections() {
	streamHTTPClient.CloseIdleConnections()
}

// ---------------------------------------------------------------------------
// Test hook and constants
// ---------------------------------------------------------------------------

// TestAPIURL is overridden in tests to point at a local httptest server.
var TestAPIURL string

// AnthropicMessagesURL is the default Anthropic Messages API endpoint.
const AnthropicMessagesURL = "https://api.anthropic.com/v1/messages"

// ---------------------------------------------------------------------------
// StreamMessagePure -delegates to AnthropicProvider for SSE streaming
// ---------------------------------------------------------------------------

// StreamMessagePure calls the Anthropic API using the default URL or
// TestAPIURL override. Used by AgentService when no explicit provider is set.
func StreamMessagePure(
	ctx context.Context,
	apiKey, modelID string,
	history []domain.TranscriptMessage,
	tools []ToolSpec,
	system string,
	callbacks StreamCallbacks,
) ([]domain.ContentBlock, string, Usage, error) {
	url := AnthropicMessagesURL
	if TestAPIURL != "" {
		url = TestAPIURL
	}
	return StreamMessagePureWithURL(ctx, url, apiKey, modelID, history, tools, system, callbacks)
}

// StreamMessagePureWithURL is the implementation that accepts an explicit URL,
// making it testable with httptest servers.
func StreamMessagePureWithURL(
	ctx context.Context,
	apiURL string,
	apiKey, modelID string,
	history []domain.TranscriptMessage,
	tools []ToolSpec,
	system string,
	callbacks StreamCallbacks,
) ([]domain.ContentBlock, string, Usage, error) {
	blocks, stopReason, usage, _, err := anthropicStreamWithURL(
		ctx, apiURL, apiKey, modelID, history, tools, system, callbacks.OnText, "", 0, callbacks.OnThinking,
	)
	return blocks, stopReason, usage, err
}

// ---------------------------------------------------------------------------
// AnthropicProvider -implements Provider for the Anthropic API
// ---------------------------------------------------------------------------

// AnthropicProvider implements Provider for the Anthropic API.
// Stateful: tracks the PTC container ID for reuse across turns.
type AnthropicProvider struct {
	mu             sync.Mutex
	containerID    string // PTC container ID, empty if not active
	thinkingBudget int    // 0 disables extended thinking
}

// SetThinkingBudget configures how many tokens of extended thinking the model
// may produce per turn. 0 disables thinking. Returns the previous value.
func (p *AnthropicProvider) SetThinkingBudget(n int) int {
	p.mu.Lock()
	defer p.mu.Unlock()
	prev := p.thinkingBudget
	p.thinkingBudget = n
	return prev
}

// Name returns "anthropic".
func (p *AnthropicProvider) Name() string { return "anthropic" }

// FetchModels retrieves the list of available models from the Anthropic API.
func (p *AnthropicProvider) FetchModels(apiKey string) ([]domain.APIModelInfo, error) {
	httpReq, err := http.NewRequest(http.MethodGet, "https://api.anthropic.com/v1/models?limit=100", nil)
	if err != nil {
		return nil, err
	}
	httpReq.Header.Set("x-api-key", apiKey)
	httpReq.Header.Set("anthropic-version", "2023-06-01")

	resp, err := fetchModelsClient.Do(httpReq)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()

	if resp.StatusCode >= 400 {
		raw := readErrorBody(resp.Body)
		errMsg := fmt.Sprintf("HTTP %d", resp.StatusCode)
		var errResp struct {
			Error *struct {
				Type    string `json:"type"`
				Message string `json:"message"`
			} `json:"error"`
		}
		if json.Unmarshal(raw, &errResp) == nil && errResp.Error != nil {
			errMsg = fmt.Sprintf("%s: %s", errResp.Error.Type, errResp.Error.Message)
		}
		return nil, fmt.Errorf("%s", errMsg)
	}

	var listResp modelsListResponse
	if err := json.NewDecoder(resp.Body).Decode(&listResp); err != nil {
		return nil, fmt.Errorf("decoding response: %w", err)
	}
	return listResp.Data, nil
}

// StreamMessage sends a message to the Anthropic API with streaming.
func (p *AnthropicProvider) StreamMessage(
	ctx context.Context,
	apiKey, modelID string,
	history []domain.TranscriptMessage,
	tools []ToolSpec,
	system string,
	callbacks StreamCallbacks,
) ([]domain.ContentBlock, string, Usage, error) {
	p.mu.Lock()
	budget := p.thinkingBudget
	p.mu.Unlock()
	return p.StreamMessageWithBudget(ctx, apiKey, modelID, history, tools, system, callbacks, budget)
}

// StreamMessageWithBudget is StreamMessage with an explicit thinking budget,
// used by tests and by callers that want per-call control.
func (p *AnthropicProvider) StreamMessageWithBudget(
	ctx context.Context,
	apiKey, modelID string,
	history []domain.TranscriptMessage,
	tools []ToolSpec,
	system string,
	callbacks StreamCallbacks,
	thinkingBudget int,
) ([]domain.ContentBlock, string, Usage, error) {
	apiURL := AnthropicMessagesURL
	if TestAPIURL != "" {
		apiURL = TestAPIURL
	}

	p.mu.Lock()
	containerID := p.containerID
	p.mu.Unlock()

	blocks, stopReason, usage, newContainer, err := anthropicStreamWithURL(
		ctx, apiURL, apiKey, modelID, history, tools, system, callbacks.OnText, containerID, thinkingBudget, callbacks.OnThinking,
	)

	if newContainer != "" {
		p.mu.Lock()
		p.containerID = newContainer
		p.mu.Unlock()
	}

	return blocks, stopReason, usage, err
}

// ---------------------------------------------------------------------------
// Streaming implementation
// ---------------------------------------------------------------------------

// anthropicStreamWithURL is the core streaming implementation for Anthropic.
// containerID is the PTC container ID for reuse (empty on first call).
// thinkingBudget > 0 enables extended thinking for models that support it.
// onThinking is called with each thinking_delta chunk (may be nil).
// Returns (blocks, stopReason, usage, newContainerID, error).
func anthropicStreamWithURL(
	ctx context.Context,
	apiURL string,
	apiKey, modelID string,
	history []domain.TranscriptMessage,
	tools []ToolSpec,
	system string,
	onDelta func(string),
	containerID string,
	thinkingBudget int,
	onThinking func(string),
) ([]domain.ContentBlock, string, Usage, string, error) {
	msgs := buildAnthropicMessages(history)

	// System prompt as a cached content block array.
	var systemBlocks []anthropicSystemBlock
	if system != "" {
		systemBlocks = []anthropicSystemBlock{
			{
				Type:         "text",
				Text:         system,
				CacheControl: &anthropicCacheControl{Type: "ephemeral"},
			},
		}
	}

	reqBody := anthropicRequest{
		Model:     modelID,
		MaxTokens: 16384,
		Messages:  msgs,
		Stream:    true,
		Tools:     toAnthropicTools(tools, modelID),
		System:    systemBlocks,
		Container: containerID,
	}
	if thinkingBudget > 0 && supportsThinking(modelID) {
		reqBody.Thinking = &anthropicThinking{Type: "enabled", BudgetTokens: thinkingBudget}
	}

	// Server-side compaction only for models that support it (not Haiku).
	if supportsAdvancedTools(modelID) {
		reqBody.ContextManagement = &anthropicContextMgmt{
			Edits: []anthropicContextEdit{
				{Type: "compact_20260112"},
			},
		}
	}

	body, err := json.Marshal(reqBody)
	if err != nil {
		return nil, "", Usage{}, "", fmt.Errorf("marshaling request: %w", err)
	}

	httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost, apiURL, bytes.NewReader(body))
	if err != nil {
		return nil, "", Usage{}, "", fmt.Errorf("creating request: %w", err)
	}
	httpReq.Header.Set("content-type", "application/json")
	httpReq.Header.Set("x-api-key", apiKey)
	httpReq.Header.Set("anthropic-version", "2023-06-01")

	// Beta headers: prompt caching is always on; advanced features only for capable models.
	betas := []string{"prompt-caching-2024-07-31"}
	if supportsAdvancedTools(modelID) {
		betas = append(betas, "compact-2026-01-12", "advanced-tool-use-2025-11-20")
	}
	if thinkingBudget > 0 && supportsThinking(modelID) {
		betas = append(betas, "interleaved-thinking-2025-05-14")
	}
	httpReq.Header.Set("anthropic-beta", strings.Join(betas, ","))

	// Prevent proxies from injecting compression on the SSE stream.
	httpReq.Header.Set("Accept-Encoding", "identity")

	resp, err := streamHTTPClient.Do(httpReq)
	if err != nil {
		return nil, "", Usage{}, "", requestError(ctx, "anthropic", modelID, err)
	}
	defer resp.Body.Close()

	if resp.StatusCode >= 400 {
		return nil, "", Usage{}, "", httpErrorResponse("anthropic", modelID, resp, history)
	}

	tr := newTimeoutReader(resp.Body)
	defer func() { _ = tr.Close() }()
	blocks, stopReason, usage, newContainer, sseErr := parseAnthropicSSE(&lenientReader{r: tr, ctx: ctx}, onDelta, onThinking)
	var apiErr *APIError
	if errors.As(sseErr, &apiErr) {
		sseErr = newStreamAPIError("anthropic", modelID, apiErr)
	}
	return blocks, stopReason, usage, newContainer, sseErr
}

// lenientReader wraps an io.Reader and absorbs transport-level errors
// (chunked encoding issues from TLS-intercepting proxies, connection resets)
// by converting them to io.EOF. This ensures the SSE parser processes all
// data that was successfully received before the error occurred.
// When ctx is done, the saved error is the context's, so a canceled request
// is not mistaken for a dropped connection.
type lenientReader struct {
	r   io.Reader
	ctx context.Context
	err error // saved transport error, nil if clean
}

func (lr *lenientReader) Read(p []byte) (int, error) {
	n, err := lr.r.Read(p)
	if err != nil && err != io.EOF {
		// Transport error -save it and return what we got.
		lr.err = err
		if lr.ctx != nil && lr.ctx.Err() != nil {
			lr.err = fmt.Errorf("%w (%v)", lr.ctx.Err(), err)
		}
		if n > 0 {
			return n, nil // deliver buffered data, suppress error for now
		}
		return 0, io.EOF // no data left, signal clean EOF
	}
	return n, err
}
