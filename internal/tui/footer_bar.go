// Copyright (c) 2026 muxd.sh by Bata Labs
// SPDX-License-Identifier: MIT

package tui

import (
	"fmt"
	"strings"
	"time"

	"github.com/charmbracelet/lipgloss"

	"github.com/batalabs/muxd/internal/config"
	"github.com/batalabs/muxd/internal/permissions"
	"github.com/batalabs/muxd/internal/provider"
)

var footerSep = dimStyle.Render(" · ")

// minSparkSamples is how many token samples a sparkline needs to show a trend.
const minSparkSamples = 3

// defaultContextWindow is assumed when the model's window is unknown.
const defaultContextWindow = 128_000

// statusChip is one piece of the status line. Chips with a lower keep
// value are dropped first when the line does not fit.
type statusChip struct {
	text string
	keep int
}

// renderHintRow is the two lines under the input: the session status
// (emoji, model, modes, folder, session title on the left; warnings,
// context left and tokens on the right) and a dim contextual hint.
func (m Model) renderHintRow() string {
	rows := m.renderStatusRow() + "\n" + m.renderKeyHint()
	if m.height > 0 && m.height < minHeightForStatusGap {
		return rows
	}
	// A blank row separates the status line from the input block.
	return "\n" + rows
}

// minHeightForStatusGap is the terminal height below which the blank row
// above the status line is dropped to save space.
const minHeightForStatusGap = 12

// renderStatusRow fits the colourful status line to the width, dropping the
// least important chips first.
func (m Model) renderStatusRow() string {
	left, right := m.statusLeft(), m.statusRight()
	for {
		l, r := joinChips(left), joinChips(right)
		need := lipgloss.Width(l) + lipgloss.Width(r) + 6
		if m.width <= 0 || need <= m.width {
			return joinLeftRight(l, r, max(m.width, need))
		}
		if !dropWeakest(&left, &right) {
			return "  " + TruncateToWidth(l, max(10, m.width-2))
		}
	}
}

// renderKeyHint is the dim second line: what the keys do right now.
func (m Model) renderKeyHint() string {
	var hint string
	switch {
	case m.quitArmed(time.Now()):
		hint = warnStyle.Render("Press Ctrl+C again to exit")
	case m.turnActive:
		hint = dimStyle.Render("esc to interrupt · enter queues a message")
	case m.pendingAsk:
		hint = dimStyle.Render("enter to answer · esc to cancel")
	case m.suggestionVisible():
		hint = dimStyle.Render("tab to accept the suggestion · type to replace it")
	case m.attachmentsHint() != "":
		hint = mutedStyle.Render(m.attachmentsHint())
	default:
		hint = dimStyle.Render("? for shortcuts")
	}
	if m.width > 0 {
		hint = TruncateToWidth(hint, max(10, m.width-2))
	}
	return "  " + hint
}

// quitArmed reports whether a first Ctrl+C is waiting for a second.
func (m Model) quitArmed(now time.Time) bool {
	return !m.quitArmedAt.IsZero() && now.Sub(m.quitArmedAt) < quitConfirmWindow
}

// statusLeft lists the left chips: emoji and model, modes, folder, title.
func (m Model) statusLeft() []statusChip {
	var chips []statusChip
	head := ""
	if glyph := footerEmojiGlyph(m.Prefs.FooterEmoji); glyph != "" {
		head = glyph + " "
	}
	if m.modelLabel != "" {
		head += accentBoldStyle.Render(m.modelLabel)
	} else {
		head += dimStyle.Render("no model")
	}
	if budget := m.Prefs.ThinkingBudget; m.thinkingDisplay && budget > 0 {
		head += dimStyle.Render(" thinking " + formatThinkingBudget(budget))
	}
	chips = append(chips, statusChip{head, 9})
	for _, c := range m.modeChips() {
		chips = append(chips, statusChip{c, 7})
	}
	if m.Prefs.FooterCwd {
		chips = append(chips, statusChip{cwdStyle.Render(shortPath(MustGetwd())), 3})
	}
	if t := m.sessionTitle(); m.Prefs.FooterSession && t != "" {
		chips = append(chips, statusChip{titleStyle.Render(truncateRunes(t, 32)), 2})
	}
	if worker := m.footerWorker(); worker != "" && worker != "local worker" {
		chips = append(chips, statusChip{dimStyle.Render(worker), 4})
	}
	return chips
}

// statusRight lists the right chips: warnings, context left, tokens.
func (m Model) statusRight() []statusChip {
	var chips []statusChip
	if m.warnings > 0 {
		chips = append(chips, statusChip{warnLineStyle.Render(fmt.Sprintf("%s %d", glyphWarn, m.warnings)), 5})
	}
	if n := len(m.Prefs.DisabledToolsSet()); n > 0 {
		chips = append(chips, statusChip{dimStyle.Render(fmt.Sprintf("%d tools off", n)), 1})
	}
	if left := m.contextLeft(); left >= 0 {
		chips = append(chips, statusChip{contextStyle(left).Render(fmt.Sprintf("%d%% context left", left)), 6})
	}
	if m.Prefs.FooterTokens && m.inputTokens+m.outputTokens > 0 {
		chips = append(chips, statusChip{m.tokenChip(), 1})
	}
	return chips
}

// contextStyle colours the context-left chip green, then yellow, then red.
func contextStyle(left int) lipgloss.Style {
	switch {
	case left < 20:
		return badStyle
	case left < 50:
		return lipgloss.NewStyle().Foreground(colWarnText)
	}
	return okStyle
}

// sessionTitle is the current session's title, or "" before it has one.
func (m Model) sessionTitle() string {
	if m.Session == nil {
		return ""
	}
	t := strings.TrimSpace(m.Session.Title)
	if t == "New Session" {
		return ""
	}
	return t
}

func joinChips(chips []statusChip) string {
	parts := make([]string, len(chips))
	for i, c := range chips {
		parts[i] = c.text
	}
	return strings.Join(parts, footerSep)
}

// dropWeakest removes the lowest-keep chip from either side, never the
// model (the first left chip). It reports false when nothing can go.
func dropWeakest(left, right *[]statusChip) bool {
	side, idx, best := 0, -1, 1<<30
	for i, c := range *left {
		if i > 0 && c.keep < best {
			side, idx, best = 0, i, c.keep
		}
	}
	for i, c := range *right {
		if c.keep < best {
			side, idx, best = 1, i, c.keep
		}
	}
	if idx < 0 {
		return false
	}
	target := left
	if side == 1 {
		target = right
	}
	*target = append((*target)[:idx:idx], (*target)[idx+1:]...)
	return true
}

// modeChips name the agent mode and permission mode when not the defaults,
// coloured by meaning.
func (m Model) modeChips() []string {
	var chips []string
	switch m.chatMode {
	case ModeAsk:
		chips = append(chips, lipgloss.NewStyle().Foreground(colInfo).Render("ask mode"))
	case ModeArchitect:
		chips = append(chips, lipgloss.NewStyle().Foreground(colWarn).Render("architect mode"))
	}
	switch permissions.NormalizeMode(m.Prefs.PermissionsMode) {
	case permissions.ModeAcceptEdits:
		chips = append(chips, okStyle.Render("⏵⏵ accept edits"))
	case permissions.ModeFullAuto:
		chips = append(chips, lipgloss.NewStyle().Foreground(colYolo).Bold(true).Render("⏵⏵ full auto"))
	}
	return chips
}

func (m Model) tokenChip() string {
	total := m.inputTokens + m.outputTokens
	chip := dimStyle.Render(formatTokens(total) + " tokens")
	if len(m.tokenSamples) >= minSparkSamples {
		chip = FooterTokens.Render(Sparkline(m.tokenSamples, 6)) + " " + chip
	}
	if m.Prefs.FooterCost && !m.Prefs.ZAICodingPlan {
		cost := provider.ModelCostWithCache(m.modelID, m.inputTokens, m.outputTokens,
			m.cacheCreationInputTokens, m.cacheReadInputTokens)
		if cost > 0 {
			chip += dimStyle.Render(fmt.Sprintf(" $%.4f", cost))
		}
	}
	return chip
}

// contextLeft is the percentage of the model's context window the last
// request left free, or -1 before the first reply.
func (m Model) contextLeft() int {
	used := m.lastInputTokens + m.lastCacheReadInputTokens + m.lastCacheCreationInputTokens
	if used <= 0 {
		return -1
	}
	window := defaultContextWindow
	if p, ok := provider.PricingMap[m.modelID]; ok && p.ContextWindow > 0 {
		window = p.ContextWindow
	}
	left := 100 - used*100/window
	return max(0, min(100, left))
}

// footerEmojiGlyph renders the footer.emoji preference: empty means the
// default emoji, "none" hides it, "muxd" is our purple mark, and anything
// else is shown as typed. The muxd mark is the same plain-text glyph the
// startup header uses, so it looks identical in every terminal and font.
func footerEmojiGlyph(value string) string {
	switch value {
	case "":
		return config.DefaultFooterEmoji
	case config.FooterEmojiNone:
		return ""
	case config.FooterEmojiMark:
		return accentBoldStyle.Render(glyphMark)
	}
	return value
}
