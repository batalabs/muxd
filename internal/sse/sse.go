// Copyright (c) 2026 muxd.sh by Bata Labs
// SPDX-License-Identifier: MIT

// Package sse provides shared SSE (Server-Sent Events) parsing utilities.
package sse

import (
	"bufio"
	"encoding/json"
	"errors"
	"io"
	"strings"

	"github.com/batalabs/muxd/internal/provider"
)

// Event represents a parsed server-sent event.
type Event struct {
	Type                     string // "delta", "thinking_delta", "tool_start", "tool_done", "stream_done", "ask_user", "turn_done", "error", "compacted", "titled", "retrying", "pipeline_progress"
	DeltaText                string
	ThinkingDeltaText        string
	ToolUseID                string
	ToolName                 string
	ToolInput                map[string]any
	ToolResult               string
	ToolIsError              bool
	InputTokens              int
	OutputTokens             int
	CacheCreationInputTokens int
	CacheReadInputTokens     int
	StopReason               string
	AskID                    string
	AskPrompt                string
	ErrorMsg                 string
	// ProviderError is set when the worker reported a classified provider
	// failure, so the terminal can explain it in plain language.
	ProviderError *provider.ProviderError
	Title         string
	Tags          string
	ModelUsed     string
	RetryAttempt  int
	RetryWaitMs   int
	RetryMessage  string
	// Pipeline lists the parallel tool's sub-agent tasks in a
	// "pipeline_progress" event.
	Pipeline []PipelineTask
}

// PipelineTask is one sub-agent task in a "pipeline_progress" event.
type PipelineTask struct {
	ID          string   `json:"id"`
	Description string   `json:"description"`
	Status      string   `json:"status"` // pending, running, done, failed, timed_out, canceled, skipped
	Activity    string   `json:"activity,omitempty"`
	ElapsedMs   int64    `json:"elapsed_ms"`
	Error       string   `json:"error,omitempty"`
	DependsOn   []string `json:"depends_on,omitempty"`
}

// ParseStream reads an SSE stream from body and calls onEvent for each parsed event.
func ParseStream(body io.Reader, onEvent func(Event)) error {
	scanner := bufio.NewScanner(body)
	scanner.Buffer(make([]byte, 0, 64*1024), 1024*1024)

	var eventType string
	sawStreamDone := false
	sawTurnDone := false
	for scanner.Scan() {
		line := scanner.Text()

		if strings.HasPrefix(line, "event: ") {
			eventType = strings.TrimPrefix(line, "event: ")
			continue
		}

		if strings.HasPrefix(line, "data: ") {
			data := strings.TrimPrefix(line, "data: ")
			evt := ParseEvent(eventType, data)
			if evt.Type != "" {
				if evt.Type == "stream_done" {
					sawStreamDone = true
				}
				if evt.Type == "turn_done" {
					sawTurnDone = true
				}
				onEvent(evt)
			}
			eventType = ""
			continue
		}
	}

	if err := scanner.Err(); err != nil {
		if (sawStreamDone || sawTurnDone) && isRecoverableErr(err) {
			return nil
		}
		return err
	}
	return nil
}

// ParseEvent parses a single SSE event from its type and JSON data.
func ParseEvent(eventType, data string) Event {
	var raw map[string]any
	if json.Unmarshal([]byte(data), &raw) != nil {
		return Event{}
	}

	evt := Event{Type: eventType}

	switch eventType {
	case "delta":
		evt.DeltaText, _ = raw["text"].(string)

	case "thinking_delta":
		evt.ThinkingDeltaText, _ = raw["text"].(string)

	case "tool_start":
		evt.ToolUseID, _ = raw["tool_use_id"].(string)
		evt.ToolName, _ = raw["tool_name"].(string)
		if ti, ok := raw["tool_input"].(map[string]any); ok {
			evt.ToolInput = ti
		}

	case "tool_done":
		evt.ToolUseID, _ = raw["tool_use_id"].(string)
		evt.ToolName, _ = raw["tool_name"].(string)
		evt.ToolResult, _ = raw["result"].(string)
		evt.ToolIsError, _ = raw["is_error"].(bool)

	case "stream_done":
		if v, ok := raw["input_tokens"].(float64); ok {
			evt.InputTokens = int(v)
		}
		if v, ok := raw["output_tokens"].(float64); ok {
			evt.OutputTokens = int(v)
		}
		if v, ok := raw["cache_creation_input_tokens"].(float64); ok {
			evt.CacheCreationInputTokens = int(v)
		}
		if v, ok := raw["cache_read_input_tokens"].(float64); ok {
			evt.CacheReadInputTokens = int(v)
		}
		evt.StopReason, _ = raw["stop_reason"].(string)

	case "ask_user":
		evt.AskID, _ = raw["ask_id"].(string)
		evt.AskPrompt, _ = raw["prompt"].(string)

	case "turn_done":
		evt.StopReason, _ = raw["stop_reason"].(string)

	case "done":
		// The worker's last event of a turn's stream; it carries nothing
		// clients need, but tells them the turn ended.

	case "error":
		evt.ErrorMsg, _ = raw["error"].(string)
		evt.ProviderError = parseProviderError(raw["provider_error"])

	case "compacted":
		evt.ModelUsed, _ = raw["model"].(string)

	case "titled":
		evt.Title, _ = raw["title"].(string)
		evt.Tags, _ = raw["tags"].(string)
		evt.ModelUsed, _ = raw["model"].(string)

	case "retrying":
		if v, ok := raw["attempt"].(float64); ok {
			evt.RetryAttempt = int(v)
		}
		if v, ok := raw["wait_ms"].(float64); ok {
			evt.RetryWaitMs = int(v)
		}
		evt.RetryMessage, _ = raw["message"].(string)

	case "pipeline_progress":
		var body struct {
			Tasks []PipelineTask `json:"tasks"`
		}
		if json.Unmarshal([]byte(data), &body) != nil {
			return Event{}
		}
		evt.Pipeline = body.Tasks

	default:
		return Event{}
	}

	return evt
}

func isRecoverableErr(err error) bool {
	if errors.Is(err, io.ErrUnexpectedEOF) {
		return true
	}
	msg := err.Error()
	return strings.Contains(msg, "unexpected EOF") ||
		strings.Contains(msg, "chunked line ends with bare LF") ||
		strings.Contains(msg, "invalid byte in chunk length")
}

// parseProviderError decodes the optional provider_error object of an error
// event. Workers that predate it simply omit the field.
func parseProviderError(value any) *provider.ProviderError {
	if value == nil {
		return nil
	}
	encoded, err := json.Marshal(value)
	if err != nil {
		return nil
	}
	var pe provider.ProviderError
	if err := json.Unmarshal(encoded, &pe); err != nil || pe.Message == "" {
		return nil
	}
	return &pe
}
