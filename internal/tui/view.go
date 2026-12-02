// Copyright (c) 2026 muxd.sh by Bata Labs
// SPDX-License-Identifier: MIT

package tui

import (
	"fmt"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"

	"github.com/batalabs/muxd/internal/domain"
	"github.com/batalabs/muxd/internal/provider"
)

// View renders the full-screen layout. Every frame passes through
// filterFrame, so only our own styling and safe links reach the terminal.
//
// After a quiet keystroke (see Model.quietKey) nothing visible changed, so
// the last frame is returned as it was. Remembering the frame is View's
// only effect, and it does not change what any later View draws.
func (m Model) View() string {
	if m.quietKey && m.frame != nil && m.frame.view != "" {
		return m.frame.view
	}
	view := filterFrame(m.view())
	if m.frame != nil {
		m.frame.view = view
	}
	return view
}

// frameCache holds the last frame View drew.
type frameCache struct{ view string }

// view renders the active overlay, the shell, or the transcript, live area
// and input.
func (m Model) view() string {
	if m.accountPicker != nil {
		return m.accountPicker.view()
	}
	// Render node picker overlay if active (hub connections)
	if m.nodePicker.IsActive() {
		return m.nodePicker.View(m.width)
	}
	// Render session picker overlay if active
	if m.picker.IsActive() {
		return m.picker.View(m.width)
	}
	if m.toolPicker.IsActive() {
		return m.toolPicker.View(m.width)
	}
	if m.configPicker.IsActive() {
		return m.configPicker.View(m.width)
	}
	if m.spinnerPicker.IsActive() {
		return m.spinnerPicker.View(m.width)
	}
	if m.localFilePicker != nil {
		return renderLocalFilePicker(*m.localFilePicker, m.width)
	}
	if m.localTransferPicker.IsActive() {
		return m.localTransferPicker.View(m.width, m.height)
	}
	if m.remoteFilePicker.IsActive() {
		return m.remoteFilePicker.View(m.width, m.height)
	}
	if m.emojiPicker.IsActive() {
		return m.emojiPicker.View(m.width)
	}

	// Render shell mode
	if m.shellActive {
		return m.renderShellView()
	}

	l := m.layout()
	chatWidth, viewportHeight := l.chatWidth, l.viewportHeight
	// Update keeps the viewport sized (syncedModel). A model built without
	// one is resized here on a copy of its blocks, since SetSize re-renders
	// them in place and View must not change the model.
	if m.width > 0 && m.height > 0 && (chatWidth != m.chatViewport.vp.Width || viewportHeight != m.chatViewport.vp.Height) {
		m.chatViewport.blocks = slices.Clone(m.chatViewport.blocks)
		m.chatViewport.SetSize(chatWidth, viewportHeight)
	}
	pw := computePaneWidths(m.width, m.rightPaneState)

	chatContent := m.highlightSelection(m.chatViewport.View())
	if m.showStartupMark() {
		chatContent = overlayStartupMark(chatContent, chatWidth)
	}
	if m.scrolledUp() {
		chatContent = overlayBottomPill(chatContent, chatWidth)
	}

	// Render right pane (empty string when hidden).
	rightPane := m.renderRightPane(pw.right, viewportHeight)

	// Join columns into a single body string.
	var body string
	if rightPane != "" {
		body = lipgloss.JoinHorizontal(lipgloss.Top, chatContent, rightPane)
	} else {
		body = chatContent
	}

	var parts []string
	if l.banner != "" {
		parts = append(parts, l.banner)
	}
	parts = append(parts, body, "")
	if l.live != "" {
		parts = append(parts, l.live, "")
	}
	parts = append(parts, l.bottom)

	return strings.Join(parts, "\n")
}

func withInlineCursor(input string, cursor int) string {
	r := []rune(input)
	if cursor < 0 {
		cursor = 0
	}
	if cursor > len(r) {
		cursor = len(r)
	}
	with := make([]rune, 0, len(r)+1)
	with = append(with, r[:cursor]...)
	with = append(with, '█')
	with = append(with, r[cursor:]...)
	return string(with)
}

func hardWrapLine(line string, width int) []string {
	if width < 1 {
		width = 1
	}
	if lipgloss.Width(line) <= width {
		return []string{line}
	}
	runes := []rune(line)
	var lines []string
	for {
		// n is how many runes fit in width cells; wide runes take two.
		n, used := 0, 0
		for n < len(runes) {
			w := lipgloss.Width(string(runes[n]))
			if n > 0 && used+w > width {
				break
			}
			used += w
			n++
		}
		if n == len(runes) {
			break
		}
		// Try to break at a space within the last 20% of the line.
		cut := n
		for i := n; i > n*4/5; i-- {
			if runes[i] == ' ' {
				cut = i
				break
			}
		}
		lines = append(lines, string(runes[:cut]))
		runes = runes[cut:]
		// Trim leading space on the next line after a word break.
		if len(runes) > 0 && runes[0] == ' ' {
			runes = runes[1:]
		}
	}
	lines = append(lines, string(runes))
	return lines
}

func (m Model) lastAssistantMessage() string {
	for i := len(m.messages) - 1; i >= 0; i-- {
		if m.messages[i].Role == "assistant" {
			return m.messages[i].TextContent()
		}
	}
	return ""
}

func (m Model) plainTranscript() string {
	var b strings.Builder
	for _, msg := range m.messages {
		switch msg.Role {
		case "assistant":
			b.WriteString("Assistant: ")
		case "user":
			b.WriteString("User: ")
		default:
			b.WriteString("System: ")
		}
		b.WriteString(msg.TextContent())
		b.WriteString("\n\n")
	}
	return strings.TrimSpace(b.String())
}

// PrintToScrollback appends rendered text to the chat viewport.
func PrintToScrollback(text string) tea.Cmd {
	if strings.TrimSpace(text) == "" {
		return nil
	}
	return func() tea.Msg {
		return AppendViewMsg{Text: stripTrailingBlankLines(text)}
	}
}

// PrintMessageToScrollback appends a rendered message with its raw source
// so it can be re-rendered at a different width on terminal resize.
func PrintMessageToScrollback(msg domain.TranscriptMessage, width int) tea.Cmd {
	text := FormatBlockMessage(msg, width)
	if strings.TrimSpace(text) == "" {
		return nil
	}
	return func() tea.Msg {
		return AppendViewMsg{Text: stripTrailingBlankLines(text), Raw: msg}
	}
}

// renderTurnError shows why a turn failed. A classified provider failure gets
// its plain-language explanation and next step, with the provider's own text
// dimmed underneath for troubleshooting.
func (m Model) renderTurnError(err error) string {
	w := m.chatWidth()
	if w < 20 {
		w = 80
	}
	pe, ok := provider.AsProviderError(err)
	if !ok {
		return m.renderError("✗ " + err.Error())
	}
	var lines []string
	for i, l := range WrapWords(sanitizeText(pe.Message), w-2) {
		prefix := "  "
		if i == 0 {
			prefix = glyphFail + " "
		}
		lines = append(lines, ErrorLineStyle.Render(prefix+l))
	}
	if detail := providerErrorDetail(pe); detail != "" {
		for i, l := range WrapWords(detail, w-len(resultPad)-1) {
			prefix := resultPad
			if i == 0 {
				prefix = resultIndent
			}
			lines = append(lines, FooterDim.Render(prefix+l))
		}
	}
	return strings.Join(lines, "\n")
}

// providerErrorDetail is the provider's own error text, shortened.
func providerErrorDetail(pe *provider.ProviderError) string {
	raw := strings.TrimSpace(sanitizeText(pe.Raw))
	if raw == "" {
		return ""
	}
	if utf8.RuneCountInString(raw) > 200 {
		raw = string([]rune(raw)[:200]) + "…"
	}
	label := pe.Provider
	if pe.Status > 0 {
		label += fmt.Sprintf(" HTTP %d", pe.Status)
	}
	if label == "" {
		return raw
	}
	return label + ": " + raw
}

// renderError wraps an error message to the chat column width, so it does
// not run under the activity panel, and styles it.
func (m Model) renderError(msg string) string {
	w := m.chatWidth()
	if w < 20 {
		w = 80
	}
	lines := WrapWords(sanitizeText(msg), w-2)
	var styled []string
	for _, l := range lines {
		styled = append(styled, ErrorLineStyle.Render(l))
	}
	return strings.Join(styled, "\n")
}

// stripTrailingBlankLines removes trailing lines that are empty or
// whitespace-only, since the viewport already puts a blank line between
// blocks.
func stripTrailingBlankLines(s string) string {
	lines := strings.Split(s, "\n")
	end := len(lines)
	for end > 0 && strings.TrimSpace(lines[end-1]) == "" {
		end--
	}
	if end == 0 {
		return ""
	}
	return strings.Join(lines[:end], "\n")
}

// TimeAgo returns a human-readable time-ago string.
func TimeAgo(t time.Time) string {
	d := time.Since(t)
	switch {
	case d < time.Minute:
		return "just now"
	case d < time.Hour:
		return fmt.Sprintf("%dm ago", int(d.Minutes()))
	case d < 24*time.Hour:
		return fmt.Sprintf("%dh ago", int(d.Hours()))
	default:
		return fmt.Sprintf("%dd ago", int(d.Hours()/24))
	}
}
