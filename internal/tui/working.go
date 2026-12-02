// Copyright (c) 2026 muxd.sh by Bata Labs
// SPDX-License-Identifier: MIT

package tui

import (
	"fmt"
	"strings"
	"time"

	"github.com/charmbracelet/lipgloss"
)

// workFrames is the glyph cycle of the working indicator; it breathes from
// a dot to a full star and back.
var workFrames = []string{"·", "✢", "✶", "✻", "✽", "✻", "✶", "✢"}

// workGerunds rotate while a turn runs. They are muxd's own.
var workGerunds = []string{
	"Thinking", "Untangling", "Tinkering", "Muxing", "Weaving", "Sketching",
	"Wrangling", "Assembling", "Sifting", "Spelunking", "Calibrating",
	"Percolating", "Noodling", "Composing", "Reticulating", "Distilling",
	"Rummaging", "Puzzling", "Forging", "Orchestrating",
}

// gerundPeriod is how long one gerund stays before the next.
const gerundPeriod = 6 * time.Second

// workGerund picks the gerund for a turn that started at start, now.
func workGerund(start, now time.Time) string {
	seed := int(start.UnixNano()/int64(time.Millisecond)) % len(workGerunds)
	if seed < 0 {
		seed = -seed
	}
	step := int(now.Sub(start) / gerundPeriod)
	return workGerunds[(seed+step)%len(workGerunds)] + glyphEllipsis
}

// shimmer draws text in the accent with one brighter letter sweeping across.
func shimmer(text string, tick int) string {
	r := []rune(text)
	pos := tick % (len(r) + 8)
	var b strings.Builder
	for i, c := range r {
		style := accentStyle
		if i == pos || i == pos-1 {
			style = lipgloss.NewStyle().Foreground(colText)
		}
		b.WriteString(style.Render(string(c)))
	}
	return b.String()
}

// renderWorking is the status line shown above the input while a turn runs:
// "✶ Wrangling… (12s · ↓ 1.4k tokens · esc to interrupt)".
func (m Model) renderWorking(width int) string {
	now := time.Now()
	label := workGerund(m.turnStartTime, now)
	if s := m.retryStatus(); s != "" {
		label = s
	}
	glyph := accentStyle.Render(workFrames[m.workTick%len(workFrames)])
	var stats []string
	stats = append(stats, fmt.Sprintf("%ds", int(now.Sub(m.turnStartTime).Seconds())))
	if tokens := m.turnTokens(); tokens > 0 {
		arrow := "↑"
		if m.streaming {
			arrow = "↓"
		}
		stats = append(stats, arrow+" "+formatTokens(tokens)+" tokens")
	}
	if n := len(m.pendingQueue); n > 0 {
		stats = append(stats, fmt.Sprintf("%d queued", n))
	}
	stats = append(stats, "esc to interrupt")
	line := glyph + " " + shimmer(label, m.workTick) + " " + dimStyle.Render("("+strings.Join(stats, " · ")+")")
	if width > 0 && lipgloss.Width(line) > width {
		line = glyph + " " + accentStyle.Render(label) + " " + dimStyle.Render("("+stats[0]+" · esc)")
	}
	return line
}

// retryStatus is a provider retry notice to show instead of the gerund.
func (m Model) retryStatus() string {
	s := m.toolStatus
	for _, p := range []string{"", "Thinking", "Running ", "Finished "} {
		if s == p || (p != "" && strings.HasPrefix(s, p)) {
			return ""
		}
	}
	return s
}

// turnTokens estimates the tokens produced this turn: finished calls plus
// roughly four characters per token still streaming.
func (m Model) turnTokens() int {
	return max(0, m.outputTokens-m.turnTokenBase) + len(m.streamBuf)/4
}
