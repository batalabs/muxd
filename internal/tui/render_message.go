// Copyright (c) 2026 muxd.sh by Bata Labs
// SPDX-License-Identifier: MIT

package tui

import (
	"fmt"
	"strings"

	"github.com/batalabs/muxd/internal/domain"
)

// FormatBlockMessage renders a transcript message that may contain structured
// content blocks. Falls back to FormatMessageForScrollback for plain messages.
func FormatBlockMessage(msg domain.TranscriptMessage, width int) string {
	msg = sanitizeMessage(msg)
	if !msg.HasBlocks() {
		return FormatMessageForScrollback(msg, width)
	}

	contentWidth := max(20, width-4)
	var b strings.Builder

	switch msg.Role {
	case "assistant":
		first := true
		for _, block := range msg.Blocks {
			switch block.Type {
			case "text":
				if strings.TrimSpace(block.Text) == "" {
					continue
				}
				textMsg := domain.TranscriptMessage{Role: "assistant", Content: block.Text}
				if !first {
					b.WriteString("\n")
				}
				b.WriteString(FormatMessageForScrollback(textMsg, width))
				first = false
			case "thinking":
				// Note: thinkingDisplay preference is not checked here because
				// FormatBlockMessage is a free function without Model access.
				// Thinking blocks are always rendered in replay path (Phase 1 tradeoff).
				if strings.TrimSpace(block.Text) == "" {
					continue
				}
				if !first {
					b.WriteString("\n")
				}
				b.WriteString(renderThinking(block.Text, contentWidth, true))
				first = false
			case "tool_use":
				if !first {
					b.WriteString("\n")
				}
				b.WriteString(FormatToolUse(block, contentWidth))
				first = false
			}
		}
		if first {
			return AsstIconStyle.Render(glyphDot+" ") + "(no text)"
		}

	case "user":
		firstResult := true
		for _, block := range msg.Blocks {
			if block.Type == "tool_result" {
				if !firstResult {
					b.WriteString("\n")
				}
				b.WriteString(FormatToolResult(block.ToolName, block.ToolResult, block.IsError, contentWidth, 0))
				firstResult = false
			}
		}

	default:
		return FormatMessageForScrollback(msg, width)
	}

	return b.String()
}

// FormatMessageForScrollback renders a single transcript message into a
// styled string ready to be printed into the terminal scrollback.
func FormatMessageForScrollback(msg domain.TranscriptMessage, width int) string {
	msg = sanitizeMessage(msg)
	contentWidth := max(20, width-4)

	switch msg.Role {
	case "user":
		// Build display text, inserting image placeholders for image blocks.
		displayText := msg.Content
		if msg.HasBlocks() {
			var parts []string
			for _, blk := range msg.Blocks {
				switch blk.Type {
				case "image":
					size := len(blk.Base64Data) * 3 / 4
					parts = append(parts, fmt.Sprintf("[image: %s (%s)]", blk.ImagePath, formatBytes(size)))
				case "text":
					parts = append(parts, blk.Text)
				}
			}
			displayText = strings.Join(parts, "\n")
		}
		return renderUserEcho(displayText, width)

	case "assistant":
		lines := RenderAssistantLines(msg.Content, contentWidth-2)
		if len(lines) == 0 {
			return AsstIconStyle.Render(glyphDot + " ")
		}
		var b strings.Builder
		first := lines[0]
		if strings.HasPrefix(first, "Error:") {
			first = ErrorLineStyle.Render(first)
		}
		b.WriteString(AsstIconStyle.Render(glyphDot+" ") + first)
		for i := 1; i < len(lines); i++ {
			line := lines[i]
			if strings.HasPrefix(line, "Error:") {
				line = ErrorLineStyle.Render(line)
			}
			b.WriteString("\n  " + line)
		}
		return b.String()

	default:
		wrapped := WrapWords(msg.Content, contentWidth)
		var b strings.Builder
		for i, line := range wrapped {
			if i > 0 {
				b.WriteString("\n")
			}
			b.WriteString(WelcomeStyle.Render(line))
		}
		return b.String()
	}
}

// FormatConsultResponse renders a second-opinion response from the consult model
// with a header, dividers, and styled text for display in terminal scrollback.
func FormatConsultResponse(model, text string, width int) string {
	if width < 20 {
		width = 80
	}
	dividerWidth := width - 4
	if dividerWidth < 10 {
		dividerWidth = 10
	}
	divider := strings.Repeat("\u2500", dividerWidth)

	label := "Second Opinion"
	if model != "" {
		label = "Second Opinion (" + model + ")"
	}

	var b strings.Builder
	b.WriteString(FooterHead.Render("\U0001f52e " + label))
	b.WriteString("\n")
	b.WriteString(FooterMeta.Render(divider))
	b.WriteString("\n")

	// Render the response through the same markdown pipeline as assistant messages.
	contentWidth := width - 4
	if contentWidth < 20 {
		contentWidth = 20
	}
	rendered := RenderAssistantLines(text, contentWidth)
	for _, line := range rendered {
		b.WriteString("  " + line + "\n")
	}

	b.WriteString(FooterMeta.Render(divider))
	return b.String()
}
