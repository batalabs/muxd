// Copyright (c) 2026 muxd.sh by Bata Labs
// SPDX-License-Identifier: MIT

package provider

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"strings"

	"github.com/batalabs/muxd/internal/domain"
)

const ollamaDefaultURL = "http://localhost:11434"

var ollamaBaseURL = ollamaDefaultURL

// SetOllamaBaseURL configures the Ollama endpoint.
// The URL is validated to prevent SSRF: scheme must be http/https and the
// host must resolve to a loopback or private network address.
func SetOllamaBaseURL(raw string) {
	// Strip control characters (null bytes, etc.) that may be pasted or
	// read from a corrupted config file — these cause net/url parse failures.
	raw = strings.Map(func(r rune) rune {
		if r < 32 && r != '\n' && r != '\t' {
			return -1
		}
		return r
	}, strings.TrimSpace(raw))
	if raw == "" {
		ollamaBaseURL = ollamaDefaultURL
		return
	}
	raw = strings.TrimRight(raw, "/")

	parsed, err := url.Parse(raw)
	if err != nil || (parsed.Scheme != "http" && parsed.Scheme != "https") || parsed.Host == "" {
		ollamaBaseURL = ollamaDefaultURL
		return
	}

	// Restrict to loopback and private network hosts to prevent SSRF.
	// Ollama is always a locally-run service; public/cloud hosts are rejected.
	host := parsed.Hostname()
	if !isPrivateHost(host) {
		ollamaBaseURL = ollamaDefaultURL
		return
	}

	// Reconstruct from parsed components only — no user path/query/fragment.
	ollamaBaseURL = parsed.Scheme + "://" + parsed.Host
}

// isPrivateHost returns true when host is a loopback address, an unqualified
// hostname (e.g. "mybox"), or falls within a private IP range (RFC 1918 /
// RFC 4193). Public IP addresses and hostnames with dots are rejected to
// prevent SSRF to external services.
func isPrivateHost(host string) bool {
	// Bare hostname with no dots — treat as local (e.g. "localhost", "mybox").
	if !strings.Contains(host, ".") && !strings.Contains(host, ":") {
		return true
	}
	ip := net.ParseIP(host)
	if ip == nil {
		// Dotted hostname we can't resolve statically — reject.
		return false
	}
	// Loopback: 127.0.0.0/8, ::1
	if ip.IsLoopback() {
		return true
	}
	// Private ranges: 10/8, 172.16/12, 192.168/16, fc00::/7
	privateRanges := []string{
		"10.0.0.0/8",
		"172.16.0.0/12",
		"192.168.0.0/16",
		"fc00::/7",
	}
	for _, cidr := range privateRanges {
		_, network, _ := net.ParseCIDR(cidr)
		if network.Contains(ip) {
			return true
		}
	}
	return false
}

type OllamaProvider struct{}

func (p *OllamaProvider) Name() string { return "ollama" }

func (p *OllamaProvider) FetchModels(_ string) ([]domain.APIModelInfo, error) {
	// CodeQL: ollamaBaseURL is validated in SetOllamaBaseURL to contain only
	// http:// or https:// scheme + alphanumeric host[:port]. User configures
	// their own local Ollama instance; this is not a web-facing endpoint.
	req, err := http.NewRequest(http.MethodGet, ollamaBaseURL+"/api/tags", nil) // lgtm [go/request-forgery]
	if err != nil {
		return nil, err
	}
	resp, err := fetchModelsClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()

	if resp.StatusCode >= 400 {
		raw := readErrorBody(resp.Body)
		return nil, fmt.Errorf("ollama HTTP %d: %s", resp.StatusCode, string(raw))
	}

	var parsed struct {
		Models []struct {
			Name string `json:"name"`
		} `json:"models"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&parsed); err != nil {
		return nil, fmt.Errorf("decoding ollama models: %w", err)
	}

	out := make([]domain.APIModelInfo, 0, len(parsed.Models))
	for _, m := range parsed.Models {
		out = append(out, domain.APIModelInfo{ID: m.Name, DisplayName: m.Name})
	}
	return out, nil
}

func (p *OllamaProvider) StreamMessage(
	ctx context.Context,
	_ string,
	modelID string,
	history []domain.TranscriptMessage,
	tools []ToolSpec,
	system string,
	callbacks StreamCallbacks,
) ([]domain.ContentBlock, string, Usage, error) {
	onDelta := callbacks.OnText
	messages := buildOllamaMessages(history, system)
	toolDefs := toOllamaTools(tools)
	blocks, stopReason, usage, err := streamOllamaChat(ctx, modelID, messages, toolDefs, onDelta)
	if err != nil && len(toolDefs) > 0 && isOllamaToolsUnsupported(err) {
		// Model supports chat but not tools (e.g. some Gemma variants).
		// Retry without tools so the user still gets a response.
		return streamOllamaChat(ctx, modelID, messages, nil, onDelta)
	}
	return blocks, stopReason, usage, err
}

func streamOllamaChat(
	ctx context.Context,
	modelID string,
	messages []map[string]any,
	toolDefs []map[string]any,
	onDelta func(string),
) ([]domain.ContentBlock, string, Usage, error) {
	reqBody := struct {
		Model    string           `json:"model"`
		Messages []map[string]any `json:"messages"`
		Tools    []map[string]any `json:"tools,omitempty"`
		Stream   bool             `json:"stream"`
	}{
		Model:    modelID,
		Messages: messages,
		Tools:    toolDefs,
		Stream:   true,
	}
	body, err := json.Marshal(reqBody)
	if err != nil {
		return nil, "", Usage{}, fmt.Errorf("marshaling request: %w", err)
	}

	// CodeQL: ollamaBaseURL is validated in SetOllamaBaseURL (see comment above).
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, ollamaBaseURL+"/api/chat", bytes.NewReader(body)) // lgtm [go/request-forgery]
	if err != nil {
		return nil, "", Usage{}, fmt.Errorf("creating request: %w", err)
	}
	req.Header.Set("Content-Type", "application/json")

	resp, err := streamHTTPClient.Do(req)
	if err != nil {
		return nil, "", Usage{}, requestError(ctx, "ollama", modelID, err)
	}
	defer resp.Body.Close()

	if resp.StatusCode >= 400 {
		return nil, "", Usage{}, httpErrorResponse("ollama", modelID, resp, nil)
	}

	var text strings.Builder
	usage := Usage{}
	stopReason := "end_turn"
	type toolCall struct {
		id   string
		name string
		args map[string]any
	}
	// Ollama sends each tool call complete, possibly one per chunk, so calls
	// are appended rather than merged by their position within a chunk.
	var toolCalls []toolCall

	tr := newTimeoutReader(resp.Body)
	defer func() { _ = tr.Close() }()
	scanner := newStreamScanner(tr)
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line == "" {
			continue
		}
		var chunk struct {
			Message *struct {
				Content   string `json:"content"`
				ToolCalls []struct {
					ID       string `json:"id"`
					Type     string `json:"type"`
					Function struct {
						Name      string `json:"name"`
						Arguments any    `json:"arguments"`
					} `json:"function"`
				} `json:"tool_calls"`
			} `json:"message"`
			Done            bool   `json:"done"`
			DoneReason      string `json:"done_reason"`
			PromptEvalCount int    `json:"prompt_eval_count"`
			EvalCount       int    `json:"eval_count"`
		}
		if err := json.Unmarshal([]byte(line), &chunk); err != nil {
			continue
		}
		if chunk.Message != nil {
			if chunk.Message.Content != "" {
				text.WriteString(chunk.Message.Content)
				if onDelta != nil {
					onDelta(chunk.Message.Content)
				}
			}
			for _, tc := range chunk.Message.ToolCalls {
				toolCalls = append(toolCalls, toolCall{
					id:   tc.ID,
					name: tc.Function.Name,
					args: parseOllamaArgs(tc.Function.Arguments),
				})
			}
		}
		if chunk.PromptEvalCount > 0 {
			usage.InputTokens = chunk.PromptEvalCount
		}
		if chunk.EvalCount > 0 {
			usage.OutputTokens = chunk.EvalCount
		}
		if chunk.Done && chunk.DoneReason != "" {
			stopReason = normalizeOllamaStop(chunk.DoneReason)
		}
	}
	if err := scanner.Err(); err != nil {
		return nil, "", usage, fmt.Errorf("reading stream: %w", err)
	}

	var blocks []domain.ContentBlock
	if text.String() != "" {
		blocks = append(blocks, domain.ContentBlock{Type: "text", Text: text.String()})
	}

	if len(toolCalls) > 0 {
		for _, b := range toolCalls {
			if b.id == "" {
				// Ollama omits call IDs. A random ID keeps every call in the
				// session distinct; a per-response counter repeated each turn.
				b.id = "ollama_tool_" + strings.ReplaceAll(domain.NewUUID(), "-", "")
			}
			if b.args == nil {
				b.args = map[string]any{}
			}
			blocks = append(blocks, domain.ContentBlock{
				Type:      "tool_use",
				ToolUseID: b.id,
				ToolName:  b.name,
				ToolInput: b.args,
			})
		}
		stopReason = "tool_use"
	}

	return blocks, stopReason, usage, nil
}

func isOllamaToolsUnsupported(err error) bool {
	msg := strings.ToLower(err.Error())
	return strings.Contains(msg, "does not support tools")
}

func buildOllamaMessages(history []domain.TranscriptMessage, system string) []map[string]any {
	msgs := make([]map[string]any, 0, len(history)+1)
	if strings.TrimSpace(system) != "" {
		msgs = append(msgs, map[string]any{
			"role":    "system",
			"content": system,
		})
	}
	for _, m := range history {
		if m.Role != "user" && m.Role != "assistant" {
			continue
		}
		if m.HasBlocks() {
			if m.Role == "assistant" {
				var textParts []string
				var toolCalls []map[string]any
				for _, blk := range m.Blocks {
					switch blk.Type {
					case "text":
						if strings.TrimSpace(blk.Text) != "" {
							textParts = append(textParts, blk.Text)
						}
					case "tool_use":
						toolCalls = append(toolCalls, map[string]any{
							"id":   blk.ToolUseID,
							"type": "function",
							"function": map[string]any{
								"name":      blk.ToolName,
								"arguments": blk.ToolInput,
							},
						})
					}
				}
				msg := map[string]any{
					"role":    "assistant",
					"content": strings.Join(textParts, "\n"),
				}
				if len(toolCalls) > 0 {
					msg["tool_calls"] = toolCalls
				}
				msgs = append(msgs, msg)
				continue
			}

			// User tool_result blocks are represented as tool messages.
			for _, blk := range m.Blocks {
				if blk.Type != "tool_result" {
					continue
				}
				msg := map[string]any{
					"role":    "tool",
					"content": blk.ToolResult,
				}
				if blk.ToolName != "" {
					msg["name"] = blk.ToolName
				}
				if blk.ToolUseID != "" {
					msg["tool_call_id"] = blk.ToolUseID
				}
				msgs = append(msgs, msg)
			}

			// Preserve any regular user text and images in block-form messages.
			var userTextParts []string
			var images []string
			for _, blk := range m.Blocks {
				switch blk.Type {
				case "text":
					if strings.TrimSpace(blk.Text) != "" {
						userTextParts = append(userTextParts, blk.Text)
					}
				case "image":
					images = append(images, blk.Base64Data)
				}
			}
			if len(userTextParts) > 0 || len(images) > 0 {
				msg := map[string]any{
					"role":    "user",
					"content": strings.Join(userTextParts, "\n"),
				}
				if len(images) > 0 {
					msg["images"] = images
				}
				msgs = append(msgs, msg)
			}
			continue
		}

		content := strings.TrimSpace(m.Content)
		if content == "" {
			continue
		}
		msgs = append(msgs, map[string]any{
			"role":    m.Role,
			"content": content,
		})
	}
	return msgs
}

func toOllamaTools(specs []ToolSpec) []map[string]any {
	if len(specs) == 0 {
		return nil
	}
	out := make([]map[string]any, 0, len(specs))
	for _, s := range specs {
		props := make(map[string]any, len(s.Properties))
		for k, v := range s.Properties {
			props[k] = convertOllamaProp(v)
		}
		req := s.Required
		if req == nil {
			req = []string{}
		}
		out = append(out, map[string]any{
			"type": "function",
			"function": map[string]any{
				"name":        s.Name,
				"description": s.Description,
				"parameters": map[string]any{
					"type":       "object",
					"properties": props,
					"required":   req,
				},
			},
		})
	}
	return out
}

func convertOllamaProp(v ToolProp) map[string]any {
	prop := map[string]any{"type": v.Type}
	if v.Description != "" {
		prop["description"] = v.Description
	}
	if len(v.Enum) > 0 {
		prop["enum"] = v.Enum
	}
	if v.Items != nil {
		prop["items"] = convertOllamaProp(*v.Items)
	}
	if len(v.Properties) > 0 {
		nested := make(map[string]any, len(v.Properties))
		for k, np := range v.Properties {
			nested[k] = convertOllamaProp(np)
		}
		prop["properties"] = nested
	}
	if len(v.Required) > 0 {
		prop["required"] = v.Required
	}
	return prop
}

func parseOllamaArgs(v any) map[string]any {
	switch t := v.(type) {
	case map[string]any:
		return t
	case string:
		var m map[string]any
		if json.Unmarshal([]byte(t), &m) == nil {
			return m
		}
	}
	if v != nil {
		if b, err := json.Marshal(v); err == nil {
			var m map[string]any
			if json.Unmarshal(b, &m) == nil {
				return m
			}
		}
	}
	return map[string]any{}
}

func normalizeOllamaStop(reason string) string {
	switch strings.TrimSpace(strings.ToLower(reason)) {
	case "", "stop":
		return "end_turn"
	default:
		return reason
	}
}
