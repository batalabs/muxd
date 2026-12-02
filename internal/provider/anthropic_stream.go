// Copyright (c) 2026 muxd.sh by Bata Labs
// SPDX-License-Identifier: MIT

package provider

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"

	"github.com/batalabs/muxd/internal/domain"
)

// ---------------------------------------------------------------------------
// SSE event types
// ---------------------------------------------------------------------------

type sseEvent struct {
	Type         string `json:"type"`
	Index        int    `json:"index"`
	ContentBlock *struct {
		Type   string `json:"type"`
		ID     string `json:"id"`
		Name   string `json:"name"`
		Caller *struct {
			Type   string `json:"type"`
			ToolID string `json:"tool_id"`
		} `json:"caller"`
		// ToolUseID for code_execution_tool_result blocks.
		ToolUseID string `json:"tool_use_id"`
		// Content for tool_search_tool_result and code_execution_tool_result.
		Content json.RawMessage `json:"content"`
		// Data is the opaque payload of a redacted_thinking block.
		Data string `json:"data"`
	} `json:"content_block"`
	Delta struct {
		Type        string `json:"type"`
		Text        string `json:"text"`
		PartialJSON string `json:"partial_json"`
		StopReason  string `json:"stop_reason"`
		Content     string `json:"content"`   // compaction_delta
		Thinking    string `json:"thinking"`  // thinking_delta
		Signature   string `json:"signature"` // signature_delta
	} `json:"delta"`
	Usage struct {
		InputTokens              int `json:"input_tokens"`
		OutputTokens             int `json:"output_tokens"`
		CacheCreationInputTokens int `json:"cache_creation_input_tokens"`
		CacheReadInputTokens     int `json:"cache_read_input_tokens"`
	} `json:"usage"`
	Message *struct {
		Usage struct {
			InputTokens              int `json:"input_tokens"`
			OutputTokens             int `json:"output_tokens"`
			CacheCreationInputTokens int `json:"cache_creation_input_tokens"`
			CacheReadInputTokens     int `json:"cache_read_input_tokens"`
		} `json:"usage"`
		Container *struct {
			ID        string `json:"id"`
			ExpiresAt string `json:"expires_at"`
		} `json:"container"`
	} `json:"message"`
	// Error is populated for SSE error events sent mid-stream.
	Error *struct {
		Type    string `json:"type"`
		Message string `json:"message"`
	} `json:"error"`
}

// codeExecutionContent is the inner content of a code_execution_tool_result block.
type codeExecutionContent struct {
	Stdout     string `json:"stdout"`
	Stderr     string `json:"stderr"`
	ReturnCode int    `json:"return_code"`
}

// streamBlock tracks an in-flight content block during SSE streaming.
type streamBlock struct {
	blockType    string
	toolID       string
	toolName     string
	textBuf      strings.Builder
	jsonBuf      strings.Builder
	thinkBuf     strings.Builder
	signature    string
	callerType   string // PTC: "code_execution_20250825" or empty for direct
	callerToolID string // PTC: the server_tool_use ID that spawned this call
}

// ---------------------------------------------------------------------------
// SSE parsing
// ---------------------------------------------------------------------------

// parseAnthropicSSE parses the Anthropic SSE stream and returns content blocks.
// The body should be a *lenientReader so transport errors (chunked encoding,
// connection resets) are absorbed and all buffered data is processed.
// onThinking is called with each thinking_delta chunk (may be nil).
// Returns (blocks, stopReason, usage, containerID, error).
func parseAnthropicSSE(body io.Reader, onDelta func(string), onThinking func(string)) ([]domain.ContentBlock, string, Usage, string, error) {
	var blocks []streamBlock
	usage := Usage{}
	stopReason := ""
	containerID := ""

	scanner := newStreamScanner(body)
	for scanner.Scan() {
		data, ok := sseData(scanner.Text())
		if !ok {
			continue
		}

		var event sseEvent
		if json.Unmarshal([]byte(data), &event) != nil {
			continue
		}

		switch event.Type {
		case "error":
			// Mid-stream error from the API (e.g., overloaded_error).
			errType := ""
			errMsg := "unknown API error"
			if event.Error != nil {
				errType = event.Error.Type
				errMsg = event.Error.Message
			}
			return assembleBlocks(blocks), stopReason, usage, containerID,
				&APIError{StatusCode: 0, ErrorType: errType, Message: errMsg}

		case "message_start":
			if event.Message != nil {
				usage.InputTokens = event.Message.Usage.InputTokens
				usage.CacheCreationInputTokens = event.Message.Usage.CacheCreationInputTokens
				usage.CacheReadInputTokens = event.Message.Usage.CacheReadInputTokens
				if event.Message.Container != nil {
					containerID = event.Message.Container.ID
				}
			}

		case "content_block_start":
			sb := streamBlock{}
			if event.ContentBlock != nil {
				sb.blockType = event.ContentBlock.Type
				sb.toolID = event.ContentBlock.ID
				sb.toolName = event.ContentBlock.Name

				// PTC caller tracking.
				if event.ContentBlock.Caller != nil {
					sb.callerType = event.ContentBlock.Caller.Type
					sb.callerToolID = event.ContentBlock.Caller.ToolID
				}

				// redacted_thinking arrives whole in content_block_start; keep the
				// payload so it can be round-tripped to the API.
				if sb.blockType == "redacted_thinking" {
					sb.thinkBuf.WriteString(event.ContentBlock.Data)
				}

				// code_execution_tool_result: extract stdout from inline content.
				if sb.blockType == "code_execution_tool_result" && len(event.ContentBlock.Content) > 0 {
					var execResult codeExecutionContent
					if json.Unmarshal(event.ContentBlock.Content, &execResult) == nil {
						sb.textBuf.WriteString(execResult.Stdout)
					}
				}
			}
			for len(blocks) <= event.Index {
				blocks = append(blocks, streamBlock{})
			}
			blocks[event.Index] = sb

		case "content_block_delta":
			if event.Index < len(blocks) {
				switch event.Delta.Type {
				case "text_delta":
					blocks[event.Index].textBuf.WriteString(event.Delta.Text)
					if onDelta != nil {
						onDelta(event.Delta.Text)
					}
				case "input_json_delta":
					blocks[event.Index].jsonBuf.WriteString(event.Delta.PartialJSON)
				case "compaction_delta":
					// Single delta with the complete compaction summary.
					blocks[event.Index].textBuf.WriteString(event.Delta.Content)
				case "thinking_delta":
					blocks[event.Index].thinkBuf.WriteString(event.Delta.Thinking)
					if onThinking != nil {
						onThinking(event.Delta.Thinking)
					}
				case "signature_delta":
					blocks[event.Index].signature += event.Delta.Signature
				}
			}

		case "message_delta":
			if event.Usage.OutputTokens > 0 {
				usage.OutputTokens = event.Usage.OutputTokens
			}
			if event.Delta.StopReason != "" {
				stopReason = event.Delta.StopReason
			}
		}
	}

	// Check for transport errors saved by lenientReader. If the API already
	// sent a stop_reason, the response is complete -ignore the error.
	// Also ignore if we got content blocks (partial response is better than
	// no response for the retry logic to handle).
	var transportErr error
	if lr, ok := body.(*lenientReader); ok {
		transportErr = lr.err
	}
	if scanErr := scanner.Err(); scanErr != nil {
		transportErr = scanErr
	}

	if transportErr != nil && stopReason == "" {
		// If we have a text-only response (no tool_use), salvage it as a
		// normal end_turn instead of surfacing transport noise to users.
		// For tool_use turns we still fail/retry, because partial JSON is unsafe.
		// A canceled request is never salvaged: the caller stopped it.
		assembled := assembleBlocks(blocks)
		if len(assembled) > 0 && !hasToolUseBlock(assembled) && !isContextErr(transportErr) {
			return assembled, "end_turn", usage, containerID, nil
		}

		// Stream died before completion (no stop_reason received).
		// Propagate error so the retry logic gets a chance, even if we
		// received partial blocks -partial tool_use with incomplete JSON
		// is worse than a clean retry.
		return nil, "", usage, containerID, fmt.Errorf("reading stream: %w", transportErr)
	}

	return assembleBlocks(blocks), stopReason, usage, containerID, nil
}

// isContextErr reports whether err comes from a canceled or expired context.
func isContextErr(err error) bool {
	return errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded)
}

func hasToolUseBlock(blocks []domain.ContentBlock) bool {
	for _, b := range blocks {
		if b.Type == "tool_use" {
			return true
		}
	}
	return false
}

// assembleBlocks converts streamBlocks into domain.ContentBlocks.
// Skips server-side blocks (server_tool_use, tool_search_tool_result) that
// the client does not need to act on. Includes code_execution_tool_result
// stdout as informational text.
func assembleBlocks(blocks []streamBlock) []domain.ContentBlock {
	var contentBlocks []domain.ContentBlock
	for _, sb := range blocks {
		switch sb.blockType {
		case "text":
			contentBlocks = append(contentBlocks, domain.ContentBlock{
				Type: "text",
				Text: sb.textBuf.String(),
			})
		case "tool_use":
			input := map[string]any{}
			if jsonStr := sb.jsonBuf.String(); jsonStr != "" {
				if err := json.Unmarshal([]byte(jsonStr), &input); err != nil {
					fmt.Fprintf(os.Stderr, "anthropic: unmarshal tool input: %v\n", err)
				}
			}
			block := domain.ContentBlock{
				Type:      "tool_use",
				ToolUseID: sb.toolID,
				ToolName:  sb.toolName,
				ToolInput: input,
			}
			if sb.callerType != "" {
				block.CallerType = sb.callerType
				block.CallerToolID = sb.callerToolID
			}
			contentBlocks = append(contentBlocks, block)
		case "compaction":
			contentBlocks = append(contentBlocks, domain.ContentBlock{
				Type: "compaction",
				Text: sb.textBuf.String(),
			})
		case "code_execution_tool_result":
			// Include PTC code output as informational text.
			if stdout := sb.textBuf.String(); stdout != "" {
				contentBlocks = append(contentBlocks, domain.ContentBlock{
					Type: "text",
					Text: stdout,
				})
			}
		case "thinking":
			contentBlocks = append(contentBlocks, domain.ContentBlock{
				Type:      "thinking",
				Text:      sb.thinkBuf.String(),
				Signature: sb.signature,
			})
		case "redacted_thinking":
			// Safety-redacted thinking — preserve the opaque block so we can
			// round-trip it back to the API. Anthropic returns the redacted data
			// in content_block_start; we capture it via thinkBuf.
			contentBlocks = append(contentBlocks, domain.ContentBlock{
				Type: "redacted_thinking",
				Text: sb.thinkBuf.String(),
			})
			// server_tool_use, tool_search_tool_result: skip (server-side only).
		}
	}
	return contentBlocks
}
