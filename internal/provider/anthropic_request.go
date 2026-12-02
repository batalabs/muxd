// Copyright (c) 2026 muxd.sh by Bata Labs
// SPDX-License-Identifier: MIT

package provider

import (
	"encoding/json"
	"strings"

	"github.com/batalabs/muxd/internal/domain"
)

// ---------------------------------------------------------------------------
// Anthropic wire types
// ---------------------------------------------------------------------------

type modelsListResponse struct {
	Data    []domain.APIModelInfo `json:"data"`
	HasMore bool                  `json:"has_more"`
	LastID  string                `json:"last_id"`
}

type anthropicMessage struct {
	Role    string          `json:"role"`
	Content json.RawMessage `json:"content"`
}

// newTextMessage creates an anthropicMessage with a plain text content string.
func newTextMessage(role, text string) anthropicMessage {
	raw, _ := json.Marshal(text)
	return anthropicMessage{Role: role, Content: raw}
}

// newBlockMessage creates an anthropicMessage with an array of content blocks.
func newBlockMessage(role string, blocks []anthropicContentBlock) anthropicMessage {
	raw, _ := json.Marshal(blocks)
	return anthropicMessage{Role: role, Content: raw}
}

type anthropicContentBlock struct {
	Type      string                `json:"type"`
	Text      string                `json:"text,omitempty"`
	ID        string                `json:"id,omitempty"`
	Name      string                `json:"name,omitempty"`
	Input     *map[string]any       `json:"input,omitempty"`
	ToolUseID string                `json:"tool_use_id,omitempty"`
	Content   *string               `json:"content,omitempty"`
	IsError   *bool                 `json:"is_error,omitempty"`
	Source    *anthropicImageSource `json:"source,omitempty"`
	Thinking  string                `json:"thinking,omitempty"`
	Signature string                `json:"signature,omitempty"`
	Data      string                `json:"data,omitempty"` // for redacted_thinking
}

// anthropicImageSource is the source object for image content blocks.
type anthropicImageSource struct {
	Type      string `json:"type"`       // "base64"
	MediaType string `json:"media_type"` // "image/png", "image/jpeg", etc.
	Data      string `json:"data"`       // base64-encoded bytes
}

// anthropicCacheControl marks a block for ephemeral prompt caching.
// Cached blocks are charged at ~10% on subsequent requests within 5 minutes.
type anthropicCacheControl struct {
	Type string `json:"type"` // "ephemeral"
}

// anthropicSystemBlock is a content block in the system message array.
// Using an array (instead of a plain string) enables cache_control.
type anthropicSystemBlock struct {
	Type         string                 `json:"type"`
	Text         string                 `json:"text"`
	CacheControl *anthropicCacheControl `json:"cache_control,omitempty"`
}

// anthropicToolItem is a union type for standard and special Anthropic tools.
// Standard tools: Name + Description + InputSchema (+ optional AllowedCallers, DeferLoading).
// Special tools (PTC, Tool Search): Type + Name only.
type anthropicToolItem struct {
	// Required for all tools
	Name string `json:"name"`

	// Standard tool fields (omitted for special tools via omitempty)
	Description string               `json:"description,omitempty"`
	InputSchema *anthropicToolSchema `json:"input_schema,omitempty"`

	// Advanced tool use fields
	Type           string   `json:"type,omitempty"` // e.g., "code_execution_20250825"
	AllowedCallers []string `json:"allowed_callers,omitempty"`
	DeferLoading   *bool    `json:"defer_loading,omitempty"`

	// Prompt caching
	CacheControl *anthropicCacheControl `json:"cache_control,omitempty"`
}

type anthropicToolSchema struct {
	Type       string                       `json:"type"`
	Properties map[string]anthropicToolProp `json:"properties"`
	Required   []string                     `json:"required"`
}

type anthropicToolProp struct {
	Type        string                       `json:"type"`
	Description string                       `json:"description,omitempty"`
	Enum        []string                     `json:"enum,omitempty"`
	Items       *anthropicToolProp           `json:"items,omitempty"`
	Properties  map[string]anthropicToolProp `json:"properties,omitempty"`
	Required    []string                     `json:"required,omitempty"`
}

// anthropicThinking enables extended thinking on Anthropic Messages API.
// type="enabled" turns it on; budget_tokens caps how many tokens of thinking
// the model may produce per turn.
type anthropicThinking struct {
	Type         string `json:"type"`
	BudgetTokens int    `json:"budget_tokens"`
}

type anthropicRequest struct {
	Model             string                 `json:"model"`
	MaxTokens         int                    `json:"max_tokens"`
	Messages          []anthropicMessage     `json:"messages"`
	Stream            bool                   `json:"stream"`
	Tools             []anthropicToolItem    `json:"tools,omitempty"`
	System            []anthropicSystemBlock `json:"system,omitempty"`
	Container         string                 `json:"container,omitempty"` // PTC container reuse
	ContextManagement *anthropicContextMgmt  `json:"context_management,omitempty"`
	Thinking          *anthropicThinking     `json:"thinking,omitempty"`
}

// anthropicContextMgmt enables server-side context management features.
type anthropicContextMgmt struct {
	Edits []anthropicContextEdit `json:"edits"`
}

// anthropicContextEdit configures a context management strategy.
type anthropicContextEdit struct {
	Type    string                      `json:"type"`
	Trigger *anthropicCompactionTrigger `json:"trigger,omitempty"`
}

// anthropicCompactionTrigger configures when compaction fires.
type anthropicCompactionTrigger struct {
	Type  string `json:"type"`
	Value int    `json:"value"`
}

// ---------------------------------------------------------------------------
// Tool conversion
// ---------------------------------------------------------------------------

// convertAnthropicProp recursively converts a ToolProp to anthropicToolProp.
func convertAnthropicProp(v ToolProp) anthropicToolProp {
	p := anthropicToolProp{
		Type:        v.Type,
		Description: v.Description,
		Enum:        v.Enum,
	}
	if v.Items != nil {
		converted := convertAnthropicProp(*v.Items)
		p.Items = &converted
	}
	if len(v.Properties) > 0 {
		p.Properties = make(map[string]anthropicToolProp, len(v.Properties))
		for k, nested := range v.Properties {
			p.Properties[k] = convertAnthropicProp(nested)
		}
	}
	if len(v.Required) > 0 {
		p.Required = v.Required
	}
	return p
}

// supportsAdvancedTools reports whether a model supports PTC and Tool Search.
// Haiku does not. Only Opus 4.5+ and Sonnet 4.5+ do.
func supportsAdvancedTools(modelID string) bool {
	lower := strings.ToLower(modelID)
	if strings.Contains(lower, "haiku") {
		return false
	}
	return strings.Contains(lower, "opus") || strings.Contains(lower, "sonnet")
}

// supportsThinking reports whether a model accepts the thinking parameter.
// Haiku 4.x and earlier Sonnet/Opus versions do not. Conservative allowlist:
// claude-opus-4*, claude-sonnet-4*.
func supportsThinking(modelID string) bool {
	lower := strings.ToLower(modelID)
	if strings.Contains(lower, "haiku") {
		return false
	}
	return strings.Contains(lower, "opus-4") || strings.Contains(lower, "sonnet-4")
}

// toAnthropicTools converts provider-agnostic ToolSpecs to Anthropic wire format,
// prepending special tools for PTC (code_execution) and Tool Search when the
// model supports them.
func toAnthropicTools(specs []ToolSpec, modelID string) []anthropicToolItem {
	if len(specs) == 0 {
		return nil
	}

	advanced := supportsAdvancedTools(modelID)

	// Check if any tools support PTC or deferred loading.
	hasPTC := false
	hasDeferred := false
	if advanced {
		for _, s := range specs {
			for _, c := range s.AllowedCallers {
				if c == "code_execution_20250825" {
					hasPTC = true
				}
			}
			if s.DeferLoading {
				hasDeferred = true
			}
		}
	}

	items := make([]anthropicToolItem, 0, len(specs)+2)

	// Add code execution tool if any tool supports PTC.
	if hasPTC {
		items = append(items, anthropicToolItem{
			Type: "code_execution_20250825",
			Name: "code_execution",
		})
	}

	// Add tool search tool if any tool is deferred.
	if hasDeferred {
		items = append(items, anthropicToolItem{
			Type: "tool_search_tool_regex_20251119",
			Name: "tool_search_tool_regex",
		})
	}

	// Add standard tools.
	for _, s := range specs {
		props := make(map[string]anthropicToolProp, len(s.Properties))
		for k, v := range s.Properties {
			props[k] = convertAnthropicProp(v)
		}
		req := s.Required
		if req == nil {
			req = []string{}
		}
		schema := &anthropicToolSchema{
			Type:       "object",
			Properties: props,
			Required:   req,
		}
		item := anthropicToolItem{
			Name:        s.Name,
			Description: s.Description,
			InputSchema: schema,
		}
		if advanced && len(s.AllowedCallers) > 0 {
			item.AllowedCallers = s.AllowedCallers
		}
		if advanced && s.DeferLoading {
			dl := true
			item.DeferLoading = &dl
		}
		items = append(items, item)
	}

	// Mark the last tool with cache_control so the entire tool list is
	// cached as a prefix. Subsequent requests within 5 minutes pay ~10%
	// for the cached portion instead of full input token price.
	if len(items) > 0 {
		items[len(items)-1].CacheControl = &anthropicCacheControl{Type: "ephemeral"}
	}

	return items
}

// ---------------------------------------------------------------------------
// Message conversion
// ---------------------------------------------------------------------------

// buildAnthropicMessages converts transcript messages to Anthropic API format.
func buildAnthropicMessages(history []domain.TranscriptMessage) []anthropicMessage {
	msgs := make([]anthropicMessage, 0, len(history))
	for _, m := range history {
		if m.Role != "user" && m.Role != "assistant" {
			continue
		}
		if m.HasBlocks() {
			apiBlocks := make([]anthropicContentBlock, 0, len(m.Blocks))
			for _, b := range m.Blocks {
				switch b.Type {
				case "text":
					apiBlocks = append(apiBlocks, anthropicContentBlock{Type: "text", Text: b.Text})
				case "image":
					apiBlocks = append(apiBlocks, anthropicContentBlock{
						Type: "image",
						Source: &anthropicImageSource{
							Type:      "base64",
							MediaType: b.MediaType,
							Data:      b.Base64Data,
						},
					})
				case "document":
					apiBlocks = append(apiBlocks, anthropicContentBlock{
						Type: "document",
						Source: &anthropicImageSource{
							Type:      "base64",
							MediaType: b.MediaType,
							Data:      b.Base64Data,
						},
					})
				case "thinking":
					apiBlocks = append(apiBlocks, anthropicContentBlock{
						Type:      "thinking",
						Thinking:  b.Text,
						Signature: b.Signature,
					})
				case "redacted_thinking":
					apiBlocks = append(apiBlocks, anthropicContentBlock{
						Type: "redacted_thinking",
						Data: b.Text, // we stored the opaque payload in Text on inbound
					})
				case "compaction":
					content := b.Text
					apiBlocks = append(apiBlocks, anthropicContentBlock{Type: "compaction", Content: &content})
				case "tool_use":
					input := b.ToolInput
					if input == nil {
						input = map[string]any{}
					}
					apiBlocks = append(apiBlocks, anthropicContentBlock{
						Type:  "tool_use",
						ID:    b.ToolUseID,
						Name:  b.ToolName,
						Input: &input,
					})
				case "tool_result":
					// Truncate old tool results to reduce context size.
					content := truncateToolResult(b.ToolResult)
					block := anthropicContentBlock{
						Type:      "tool_result",
						ToolUseID: b.ToolUseID,
						Content:   &content,
					}
					if b.IsError {
						isErr := true
						block.IsError = &isErr
					}
					apiBlocks = append(apiBlocks, block)
				}
			}
			msgs = append(msgs, newBlockMessage(m.Role, apiBlocks))
		} else {
			msgs = append(msgs, newTextMessage(m.Role, m.Content))
		}
	}
	return msgs
}
