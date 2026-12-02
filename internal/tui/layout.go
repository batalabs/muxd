// Copyright (c) 2026 muxd.sh by Bata Labs
// SPDX-License-Identifier: MIT

package tui

import (
	"fmt"
	"strings"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
)

// screenLayout is how the full-screen view divides the rows: an optional
// update banner, the scrollable transcript, the live area and the input.
type screenLayout struct {
	banner         string
	live           string
	bottom         string
	viewportHeight int
	chatWidth      int
}

// layout computes the screen layout for the current state. View draws with
// it and Update keeps the transcript viewport sized to it, so scrolling,
// "at bottom" and mouse hit tests agree with what is on screen.
func (m Model) layout() screenLayout {
	l := screenLayout{live: alignGutter(m.renderLive(), m.width), bottom: m.renderBottom()}
	if m.updateAvailable != "" {
		label := fmt.Sprintf(" Update available: %s ", m.updateAvailable)
		l.banner = strings.Repeat(" ", max(0, m.width-len(label))) + UpdateBadgeStyle.Render(label)
	}
	used := lineCount(l.bottom) + 1
	if l.banner != "" {
		used++
	}
	if l.live != "" {
		used += lineCount(l.live) + 1
	}
	l.viewportHeight = max(1, m.height-used)
	l.chatWidth = max(1, computePaneWidths(m.width, m.rightPaneState).chat)
	return l
}

// syncViewport sizes the transcript viewport to the layout.
func (m Model) syncViewport() Model {
	if !m.chatViewport.ready || m.width == 0 || m.height == 0 {
		return m
	}
	l := m.layout()
	if l.chatWidth != m.chatViewport.vp.Width || l.viewportHeight != m.chatViewport.vp.Height {
		m.chatViewport.SetSize(l.chatWidth, l.viewportHeight)
	}
	return m
}

// scrolledUp reports whether the transcript is scrolled away from the end.
func (m Model) scrolledUp() bool {
	return m.chatViewport.ready && !m.chatViewport.IsAtBottom()
}

// bottomPillText is the label of the jump-to-bottom pill.
const bottomPillText = " ↓ Back to bottom · esc "

var bottomPillStyle = lipgloss.NewStyle().Foreground(lipgloss.Color("#FFFFFF")).Background(colAccentStrong).Bold(true)

// overlayBottomPill draws the pill centred on the last transcript row.
func overlayBottomPill(content string, width int) string {
	lines := strings.Split(content, "\n")
	pillW := lipgloss.Width(bottomPillText)
	if len(lines) == 0 || width < pillW+2 {
		return content
	}
	lines[len(lines)-1] = strings.Repeat(" ", (width-pillW)/2) + bottomPillStyle.Render(bottomPillText)
	return strings.Join(lines, "\n")
}

// pillHit reports whether a click at (x, y) lands on the pill.
func (m Model) pillHit(x, y int) bool {
	if !m.scrolledUp() {
		return false
	}
	l := m.layout()
	row := l.viewportHeight - 1
	if l.banner != "" {
		row++
	}
	pillW := lipgloss.Width(bottomPillText)
	if l.chatWidth < pillW+2 {
		return false
	}
	start := (l.chatWidth - pillW) / 2
	return y == row && x >= start && x < start+pillW
}

// handleBottomKey jumps to the end of the transcript on Esc, or on End with
// an empty prompt, while scrolled up. It reports whether it did.
func (m Model) handleBottomKey(msg tea.KeyMsg) (Model, bool) {
	if !m.scrolledUp() {
		return m, false
	}
	if msg.Type == tea.KeyEsc || (msg.Type == tea.KeyEnd && m.input == "") {
		m.chatViewport.ScrollToBottom()
		return m, true
	}
	return m, false
}
