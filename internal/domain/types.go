// Copyright (c) 2026 muxd.sh by Bata Labs
// SPDX-License-Identifier: MIT

package domain

import (
	"strings"
	"time"
)

// ContentBlock represents a structured content block in a message.
type ContentBlock struct {
	Type       string         `json:"type"`
	Text       string         `json:"text,omitempty"`
	ToolUseID  string         `json:"tool_use_id,omitempty"`
	ToolName   string         `json:"tool_name,omitempty"`
	ToolInput  map[string]any `json:"tool_input,omitempty"`
	ToolResult string         `json:"tool_result,omitempty"`
	IsError    bool           `json:"is_error,omitempty"`

	// CallerType indicates how a tool_use was invoked.
	// "direct" (standard) or "code_execution_20250825" (PTC).
	CallerType string `json:"caller_type,omitempty"`
	// CallerToolID is the server_tool_use ID that spawned a PTC tool call.
	CallerToolID string `json:"caller_tool_id,omitempty"`

	// Image support
	MediaType  string `json:"media_type,omitempty"`  // e.g. "image/png", "image/jpeg"
	Base64Data string `json:"base64_data,omitempty"` // base64-encoded image bytes
	ImagePath  string `json:"image_path,omitempty"`  // original file path (for display)

	// Signature is the Anthropic extended-thinking signature for type=="thinking" blocks.
	// Must be preserved verbatim when round-tripping thinking back to the API so the
	// server can verify the block was emitted by the model.
	Signature string `json:"signature,omitempty"`
}

// TranscriptMessage is a message with a role and content blocks.
type TranscriptMessage struct {
	Role    string
	Content string
	Blocks  []ContentBlock
	// Seq is the message's sequence number in the session store, or 0 when
	// the message was never persisted (e.g. synthetic compaction messages).
	// It stays off the wire so hosted and client payloads are unchanged.
	Seq int `json:"-"`
	// CreatedAt is when the message was stored, or zero when unknown. Like
	// Seq it stays off the wire; the worker's messages route adds it.
	CreatedAt time.Time `json:"-"`
}

// HasBlocks reports whether the message has structured content blocks.
func (m TranscriptMessage) HasBlocks() bool {
	return len(m.Blocks) > 0
}

// TextContent extracts the plain text content from a message.
func (m TranscriptMessage) TextContent() string {
	if !m.HasBlocks() {
		return m.Content
	}
	var parts []string
	for _, b := range m.Blocks {
		if b.Type == "text" {
			parts = append(parts, b.Text)
		}
	}
	return strings.Join(parts, "\n")
}

// Session holds metadata about a conversation session.
type Session struct {
	ID              string    `json:"id"`
	ProjectPath     string    `json:"project_path"`
	Title           string    `json:"title"`
	Model           string    `json:"model"`
	TotalTokens     int       `json:"total_tokens"`
	InputTokens     int       `json:"input_tokens"`
	OutputTokens    int       `json:"output_tokens"`
	MessageCount    int       `json:"message_count"`
	ParentSessionID string    `json:"parent_session_id,omitempty"`
	BranchPoint     int       `json:"branch_point,omitempty"`
	Tags            string    `json:"tags,omitempty"`
	Starred         bool      `json:"starred"`
	CreatedAt       time.Time `json:"created_at"`
	UpdatedAt       time.Time `json:"updated_at"`
}

// TagList returns the tags as a slice of strings.
func (s Session) TagList() []string {
	if s.Tags == "" {
		return nil
	}
	var tags []string
	for _, t := range strings.Split(s.Tags, ",") {
		t = strings.TrimSpace(t)
		if t != "" {
			tags = append(tags, t)
		}
	}
	return tags
}

// HasTag reports whether the session has the given tag (case-insensitive).
func (s Session) HasTag(tag string) bool {
	tag = strings.ToLower(strings.TrimSpace(tag))
	for _, t := range s.TagList() {
		if strings.ToLower(t) == tag {
			return true
		}
	}
	return false
}

// APIModelInfo holds information about an available model from a provider API.
type APIModelInfo struct {
	ID          string `json:"id"`
	DisplayName string `json:"display_name"`
	CreatedAt   string `json:"created_at"`
}

// ModelPricing holds per-million-token pricing and context window for a model.
type ModelPricing struct {
	InputPerMillion  float64 `json:"input"`
	OutputPerMillion float64 `json:"output"`
	ContextWindow    int     `json:"context_window,omitempty"` // 0 = use default (128,000)
	// CacheWritePerMillion and CacheReadPerMillion price prompt-cache writes
	// and reads. 0 means unknown, and cost estimates fall back to multiples
	// of InputPerMillion.
	CacheWritePerMillion float64 `json:"cache_write,omitempty"`
	CacheReadPerMillion  float64 `json:"cache_read,omitempty"`
}
