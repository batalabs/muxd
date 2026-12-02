// Copyright (c) 2026 muxd.sh by Bata Labs
// SPDX-License-Identifier: MIT

package provider

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"os"
	"slices"
	"strings"

	"github.com/batalabs/muxd/internal/domain"
)

// ---------------------------------------------------------------------------
// SSE parsing
// ---------------------------------------------------------------------------

type openaiSSEDelta struct {
	Choices []struct {
		Index int `json:"index"`
		Delta struct {
			Role             string               `json:"role"`
			Content          string               `json:"content"`
			ReasoningContent string               `json:"reasoning_content"`
			ToolCalls        []openaiSSEToolDelta `json:"tool_calls"`
		} `json:"delta"`
		FinishReason *string `json:"finish_reason"`
	} `json:"choices"`
	Usage *struct {
		PromptTokens     int `json:"prompt_tokens"`
		CompletionTokens int `json:"completion_tokens"`
	} `json:"usage"`
}

type openaiSSEToolDelta struct {
	Index    int    `json:"index"`
	ID       string `json:"id"`
	Type     string `json:"type"`
	Function struct {
		Name      string `json:"name"`
		Arguments string `json:"arguments"`
	} `json:"function"`
}

// ErrIncompleteStream reports a streamed response that ended before the
// provider marked it finished, so its content (notably tool arguments) may be
// cut off.
var ErrIncompleteStream = errors.New("stream ended before the response was complete")

// parseOpenAISSE parses the OpenAI SSE stream and returns content blocks.
// A stream that ends with neither a finish_reason nor [DONE], or whose tool
// arguments are not valid JSON without a finish_reason, fails with
// ErrIncompleteStream rather than passing a partial turn off as end_turn.
func parseOpenAISSE(body io.Reader, onDelta func(string), onThinking func(string)) ([]domain.ContentBlock, string, Usage, error) {
	var textBuf strings.Builder
	var thinkBuf strings.Builder
	toolBuilders := make(map[int]*openaiToolBuilder)
	usage := Usage{}
	finishReason := ""
	sawDone := false

	scanner := newStreamScanner(body)
	for scanner.Scan() {
		data, ok := sseData(scanner.Text())
		if !ok {
			continue
		}
		if data == "[DONE]" {
			sawDone = true
			break
		}

		var chunk openaiSSEDelta
		if json.Unmarshal([]byte(data), &chunk) != nil {
			continue
		}

		// Token usage
		if chunk.Usage != nil {
			usage.InputTokens = chunk.Usage.PromptTokens
			usage.OutputTokens = chunk.Usage.CompletionTokens
		}

		for _, choice := range chunk.Choices {
			// Reasoning/thinking content (e.g. GLM-5, DeepSeek-R1)
			if choice.Delta.ReasoningContent != "" {
				thinkBuf.WriteString(choice.Delta.ReasoningContent)
				if onThinking != nil {
					onThinking(choice.Delta.ReasoningContent)
				}
			}

			// Text content
			if choice.Delta.Content != "" {
				textBuf.WriteString(choice.Delta.Content)
				if onDelta != nil {
					onDelta(choice.Delta.Content)
				}
			}

			// Tool calls
			for _, tc := range choice.Delta.ToolCalls {
				builder, ok := toolBuilders[tc.Index]
				if !ok {
					builder = &openaiToolBuilder{}
					toolBuilders[tc.Index] = builder
				}
				if tc.ID != "" {
					builder.id = tc.ID
				}
				if tc.Function.Name != "" {
					builder.name = tc.Function.Name
				}
				builder.args.WriteString(tc.Function.Arguments)
			}

			if choice.FinishReason != nil {
				finishReason = *choice.FinishReason
			}
		}
	}

	// Build content blocks
	var blocks []domain.ContentBlock
	if think := thinkBuf.String(); think != "" {
		blocks = append(blocks, domain.ContentBlock{Type: "thinking", Text: think})
	}
	if text := textBuf.String(); text != "" {
		blocks = append(blocks, domain.ContentBlock{Type: "text", Text: text})
	}

	if err := scanner.Err(); err != nil && finishReason == "" {
		return nil, "", usage, fmt.Errorf("reading stream: %w", err)
	}
	if finishReason == "" && !sawDone {
		return nil, "", usage, fmt.Errorf("reading stream: %w", ErrIncompleteStream)
	}

	// Append tool calls in index order. Indices need not start at 0 or be
	// contiguous, so iterate the sorted keys rather than 0..len-1.
	for _, i := range slices.Sorted(maps.Keys(toolBuilders)) {
		builder := toolBuilders[i]
		input := map[string]any{}
		if argsStr := builder.args.String(); argsStr != "" {
			if err := json.Unmarshal([]byte(argsStr), &input); err != nil {
				if finishReason == "" {
					return nil, "", usage, fmt.Errorf("reading stream: tool %s arguments: %w", builder.name, ErrIncompleteStream)
				}
				fmt.Fprintf(os.Stderr, "openai: unmarshal tool args: %v\n", err)
			}
		}
		blocks = append(blocks, domain.ContentBlock{
			Type:      "tool_use",
			ToolUseID: builder.id,
			ToolName:  builder.name,
			ToolInput: input,
		})
	}

	return blocks, normalizeOpenAIStop(finishReason), usage, nil
}

type openaiToolBuilder struct {
	id   string
	name string
	args strings.Builder
}

// normalizeOpenAIStop maps OpenAI finish reasons to Anthropic-style stop reasons.
func normalizeOpenAIStop(reason string) string {
	switch reason {
	case "stop":
		return "end_turn"
	case "tool_calls":
		return "tool_use"
	case "length":
		return "max_tokens"
	case "content_filter":
		return "end_turn"
	default:
		if reason == "" {
			return "end_turn"
		}
		return reason
	}
}
