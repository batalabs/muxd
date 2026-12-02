// Copyright (c) 2026 muxd.sh by Bata Labs
// SPDX-License-Identifier: MIT

package agent

import (
	"fmt"
	"strings"

	"github.com/batalabs/muxd/internal/domain"
	"github.com/batalabs/muxd/internal/provider"
)

// serializeMessagesForSummary converts dropped messages to a text
// representation suitable for the compaction summary prompt.
func serializeMessagesForSummary(msgs []domain.TranscriptMessage) string {
	var b strings.Builder
	for _, m := range msgs {
		if m.HasBlocks() {
			for _, block := range m.Blocks {
				switch block.Type {
				case "text":
					fmt.Fprintf(&b, "[%s]: %s\n", m.Role, block.Text)
				case "tool_use":
					input := summarizeToolInput(block.ToolInput)
					fmt.Fprintf(&b, "[tool: %s] input: %s\n", block.ToolName, input)
				case "tool_result":
					result := block.ToolResult
					if len(result) > 200 {
						result = result[:200] + "..."
					}
					fmt.Fprintf(&b, "[result: %s] %s\n", block.ToolName, result)
				}
			}
		} else if m.Content != "" {
			fmt.Fprintf(&b, "[%s]: %s\n", m.Role, m.Content)
		}
	}

	text := b.String()
	const maxChars = 30_000
	if len(text) <= maxChars {
		return text
	}

	// Keep first 25% and last 75% when truncating.
	headSize := maxChars / 4
	tailSize := maxChars - headSize
	return text[:headSize] + "\n...[truncated]...\n" + text[len(text)-tailSize:]
}

// summarizeToolInput produces a short string representation of tool input.
func summarizeToolInput(input map[string]any) string {
	if input == nil {
		return "{}"
	}
	var parts []string
	for k, v := range input {
		s := fmt.Sprintf("%v", v)
		if len(s) > 100 {
			s = s[:100] + "..."
		}
		parts = append(parts, fmt.Sprintf("%s: %s", k, s))
	}
	result := "{" + strings.Join(parts, ", ") + "}"
	if len(result) > 300 {
		return result[:300] + "..."
	}
	return result
}

// firstLine returns the first non-empty line of s, trimmed of whitespace.
// Returns s itself (trimmed) if there are no newlines.
func firstLine(s string) string {
	for _, line := range strings.Split(s, "\n") {
		line = strings.TrimSpace(line)
		if line != "" {
			return line
		}
	}
	return strings.TrimSpace(s)
}

// countLines returns the number of non-empty lines in s.
func countLines(s string) int {
	if s == "" {
		return 0
	}
	n := 0
	for _, line := range strings.Split(s, "\n") {
		if strings.TrimSpace(line) != "" {
			n++
		}
	}
	return n
}

// summarizeToolResult produces a short single-line summary of a tool result.
func summarizeToolResult(toolName, result string) string {
	switch toolName {
	case "file_read":
		return fmt.Sprintf("[read: %d lines]", countLines(result))
	case "file_write":
		return fmt.Sprintf("[wrote: %s]", firstLine(result))
	case "file_edit":
		return fmt.Sprintf("[edited: %s]", firstLine(result))
	case "bash":
		out := result
		if len(out) > 80 {
			out = out[:80]
		}
		out = strings.ReplaceAll(out, "\n", " ")
		return fmt.Sprintf("[bash: %s]", out)
	case "grep":
		return fmt.Sprintf("[grep: %d matches]", countLines(result))
	case "glob", "list_files":
		return fmt.Sprintf("[%s: %d files]", toolName, countLines(result))
	case "web_fetch":
		return fmt.Sprintf("[fetched: %d chars]", len(result))
	case "web_search":
		return fmt.Sprintf("[search: %d results]", countLines(result))
	default:
		out := result
		if len(out) > 100 {
			out = out[:100]
		}
		out = strings.ReplaceAll(out, "\n", " ")
		return fmt.Sprintf("[%s: %s]", toolName, out)
	}
}

// summarizationModel returns the model ID for compaction summaries.
// Priority: explicit modelCompact config > cheapest model for the provider >
// main model.
func (a *Service) summarizationModel() string {
	if a.modelCompact != "" {
		return a.modelCompact
	}
	if a.prov != nil {
		if cheap := provider.CheapModel(a.prov.Name()); cheap != "" {
			return cheap
		}
	}
	return a.modelID
}

// generateCompactionSummary uses a cheap LLM to produce a structured summary
// of dropped messages. Falls back to a simple placeholder on error.
func (a *Service) generateCompactionSummary(dropped []domain.TranscriptMessage) string {
	fallback := fmt.Sprintf("[%d earlier messages were compacted. No summary available.]", len(dropped))

	serialized := serializeMessagesForSummary(dropped)
	if serialized == "" {
		return fallback
	}

	// Load context doc if available to give the summarizer more context.
	var contextDocText string
	if a.contextDocPath != "" {
		if doc, err := loadContextDoc(a.contextDocPath); err == nil {
			contextDocText = doc.FormatForPrompt()
		}
	}

	// Build the system prompt, optionally prepending the context doc.
	system := compactSummaryPrompt
	if contextDocText != "" {
		system = contextDocText + "\n\n" + compactSummaryPrompt
	}

	prompt := fmt.Sprintf("Summarize the following conversation excerpt that is being compacted to save context.\n\n---\nConversation to summarize:\n%s", serialized)

	msgs := []domain.TranscriptMessage{
		{Role: "user", Content: prompt},
	}

	sumModel := a.summarizationModel()
	var respBlocks []domain.ContentBlock
	var err error
	if a.prov == nil {
		return fallback
	}
	respBlocks, _, _, err = a.prov.StreamMessage(
		a.runCtx, a.apiKey, sumModel, msgs, nil, system, provider.StreamCallbacks{},
	)
	if err != nil {
		return fallback
	}

	var respText string
	for _, b := range respBlocks {
		if b.Type == "text" {
			respText += b.Text
		}
	}
	if strings.TrimSpace(respText) == "" {
		return fallback
	}

	return "[Conversation summary]\n\n" + strings.TrimSpace(respText)
}
