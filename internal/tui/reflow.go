// Copyright (c) 2026 muxd.sh by Bata Labs
// SPDX-License-Identifier: MIT

package tui

import (
	"strings"

	"github.com/charmbracelet/lipgloss"

	"github.com/batalabs/muxd/internal/domain"
)

// reflowBlock re-renders a raw block at the given width. TranscriptMessage
// blocks are reformatted by their dedicated renderer; plain string blocks
// (welcome banner, system notices, errors, tool results) are hard-wrapped
// line-by-line so they don't spill underneath the right pane when the user
// opens it after content has already been rendered.
func reflowBlock(raw any, width int) string {
	switch v := raw.(type) {
	case domain.TranscriptMessage:
		return FormatBlockMessage(v, width)
	case *domain.TranscriptMessage:
		return FormatBlockMessage(*v, width)
	case welcomeCard:
		return renderWelcomeCard(v, width)
	case toolGroup:
		return renderToolGroup(v, max(24, width-2))
	case string:
		return wrapStringBlock(v, width)
	default:
		return ""
	}
}

// wrapStringBlock hard-wraps each line of s to fit width using lipgloss's
// ANSI-aware width measurement. Lines that already fit are returned
// unchanged. Wider lines are rewrapped via a Width(width) style which keeps
// embedded ANSI escapes intact.
func wrapStringBlock(s string, width int) string {
	if width < 1 || s == "" {
		return s
	}
	lines := strings.Split(s, "\n")
	wrapper := lipgloss.NewStyle().Width(width)
	for i, line := range lines {
		if lipgloss.Width(line) <= width {
			continue
		}
		lines[i] = wrapper.Render(line)
	}
	return strings.Join(lines, "\n")
}
