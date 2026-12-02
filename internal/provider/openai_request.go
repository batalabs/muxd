// Copyright (c) 2026 muxd.sh by Bata Labs
// SPDX-License-Identifier: MIT

package provider

import (
	"encoding/json"
	"strings"

	"github.com/batalabs/muxd/internal/domain"
)

// ---------------------------------------------------------------------------
// OpenAI wire types
// ---------------------------------------------------------------------------

type openaiMessage struct {
	Role       string           `json:"role"`
	Content    json.RawMessage  `json:"content,omitempty"`
	ToolCalls  []openaiToolCall `json:"tool_calls,omitempty"`
	ToolCallID string           `json:"tool_call_id,omitempty"`
}

type openaiToolCall struct {
	ID       string `json:"id"`
	Type     string `json:"type"`
	Function struct {
		Name      string `json:"name"`
		Arguments string `json:"arguments"`
	} `json:"function"`
}

type openaiTool struct {
	Type     string         `json:"type"`
	Function openaiFunction `json:"function"`
}

type openaiFunction struct {
	Name        string          `json:"name"`
	Description string          `json:"description"`
	Parameters  json.RawMessage `json:"parameters"`
}

type openaiRequest struct {
	Model         string          `json:"model"`
	Messages      []openaiMessage `json:"messages"`
	Stream        bool            `json:"stream"`
	Tools         []openaiTool    `json:"tools,omitempty"`
	StreamOptions *struct {
		IncludeUsage bool `json:"include_usage"`
	} `json:"stream_options,omitempty"`
	ReasoningEffort string `json:"reasoning_effort,omitempty"`
}

// ---------------------------------------------------------------------------
// Message conversion
// ---------------------------------------------------------------------------

// buildOpenAIMessages converts transcript messages to OpenAI API format.
func buildOpenAIMessages(history []domain.TranscriptMessage, system string) []openaiMessage {
	msgs := make([]openaiMessage, 0, len(history)+1)

	// System prompt as first message
	if system != "" {
		raw, _ := json.Marshal(system)
		msgs = append(msgs, openaiMessage{Role: "system", Content: raw})
	}

	for _, m := range history {
		if m.Role != "user" && m.Role != "assistant" {
			continue
		}

		if m.HasBlocks() {
			// User messages with image/document blocks
			if m.Role == "user" {
				hasImages := false
				hasDocuments := false
				for _, b := range m.Blocks {
					if b.Type == "image" {
						hasImages = true
					}
					if b.Type == "document" {
						hasDocuments = true
					}
				}

				if hasImages {
					// Multi-part content array (vision models only).
					// Images use image_url; PDFs fall back to extracted text.
					var parts []map[string]any
					for _, b := range m.Blocks {
						switch b.Type {
						case "image":
							parts = append(parts, map[string]any{
								"type": "image_url",
								"image_url": map[string]string{
									"url": "data:" + b.MediaType + ";base64," + b.Base64Data,
								},
							})
						case "document":
							name := b.ImagePath
							if name == "" {
								name = "document.pdf"
							}
							text := b.Text
							if text == "" {
								text = "[PDF content could not be extracted]"
							}
							parts = append(parts, map[string]any{
								"type": "text",
								"text": "[" + name + "]\n" + text,
							})
						case "text":
							parts = append(parts, map[string]any{
								"type": "text",
								"text": b.Text,
							})
						}
					}
					raw, _ := json.Marshal(parts)
					msgs = append(msgs, openaiMessage{Role: "user", Content: raw})
					continue
				}

				if hasDocuments {
					// Plain string content — avoids breaking non-vision models that
					// reject multi-part arrays even when there are no image_url parts.
					var textParts []string
					for _, b := range m.Blocks {
						switch b.Type {
						case "document":
							name := b.ImagePath
							if name == "" {
								name = "document.pdf"
							}
							text := b.Text
							if text == "" {
								text = "[PDF content could not be extracted]"
							}
							textParts = append(textParts, "["+name+"]\n"+text)
						case "text":
							textParts = append(textParts, b.Text)
						}
					}
					combined := strings.Join(textParts, "\n\n")
					raw, _ := json.Marshal(combined)
					msgs = append(msgs, openaiMessage{Role: "user", Content: raw})
					continue
				}

				// Tool results message (user role with tool_result blocks)
				for _, b := range m.Blocks {
					if b.Type == "tool_result" {
						content, _ := json.Marshal(truncateToolResult(b.ToolResult))
						msgs = append(msgs, openaiMessage{
							Role:       "tool",
							Content:    content,
							ToolCallID: b.ToolUseID,
						})
					}
				}
				continue
			}

			// Assistant message with tool calls
			var textParts []string
			var toolCalls []openaiToolCall
			for _, b := range m.Blocks {
				switch b.Type {
				case "text":
					textParts = append(textParts, b.Text)
				case "tool_use":
					toolInput := b.ToolInput
					if toolInput == nil {
						toolInput = map[string]any{}
					}
					argsJSON, _ := json.Marshal(toolInput)
					tc := openaiToolCall{
						ID:   b.ToolUseID,
						Type: "function",
					}
					tc.Function.Name = b.ToolName
					tc.Function.Arguments = string(argsJSON)
					toolCalls = append(toolCalls, tc)
				}
			}

			msg := openaiMessage{Role: "assistant"}
			if len(textParts) > 0 {
				text := strings.Join(textParts, "\n")
				raw, _ := json.Marshal(text)
				msg.Content = raw
			}
			if len(toolCalls) > 0 {
				msg.ToolCalls = toolCalls
			}
			msgs = append(msgs, msg)
		} else {
			raw, _ := json.Marshal(m.Content)
			msgs = append(msgs, openaiMessage{Role: m.Role, Content: raw})
		}
	}

	return msgs
}

// convertOpenAIProp recursively converts a ToolProp to an OpenAI-compatible map.
func convertOpenAIProp(v ToolProp) map[string]any {
	prop := map[string]any{
		"type": v.Type,
	}
	if v.Description != "" {
		prop["description"] = v.Description
	}
	if len(v.Enum) > 0 {
		prop["enum"] = v.Enum
	}
	if v.Items != nil {
		prop["items"] = convertOpenAIProp(*v.Items)
	}
	if len(v.Properties) > 0 {
		nested := make(map[string]any, len(v.Properties))
		for k, np := range v.Properties {
			nested[k] = convertOpenAIProp(np)
		}
		prop["properties"] = nested
	}
	if len(v.Required) > 0 {
		prop["required"] = v.Required
	}
	return prop
}

// toOpenAITools converts provider-agnostic ToolSpecs to OpenAI wire format.
func toOpenAITools(specs []ToolSpec) []openaiTool {
	if len(specs) == 0 {
		return nil
	}
	tools := make([]openaiTool, len(specs))
	for i, s := range specs {
		props := make(map[string]any, len(s.Properties))
		for k, v := range s.Properties {
			props[k] = convertOpenAIProp(v)
		}
		req := s.Required
		if req == nil {
			req = []string{}
		}
		params := map[string]any{
			"type":       "object",
			"properties": props,
			"required":   req,
		}
		paramsJSON, _ := json.Marshal(params)
		tools[i] = openaiTool{
			Type: "function",
			Function: openaiFunction{
				Name:        s.Name,
				Description: s.Description,
				Parameters:  paramsJSON,
			},
		}
	}
	return tools
}
