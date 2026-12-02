// Copyright (c) 2026 muxd.sh by Bata Labs
// SPDX-License-Identifier: MIT

package tui

import (
	"strings"

	"github.com/charmbracelet/lipgloss"
	"github.com/muesli/termenv"

	"github.com/batalabs/muxd/internal/domain"
	"github.com/batalabs/muxd/internal/permissions"
)

// welcomeCard is the raw source of the startup header. It is stored in the
// chat viewport as-is so the header re-renders when the terminal is resized.
type welcomeCard struct {
	version string
	cwd     string
	model   string
	worker  string
	perms   string
}

// starterCommands are suggested on the startup screen.
var starterCommands = []string{"/model", "/mode", "/permissions", "/sessions", "/dashboard", "/help"}

// welcomeCard describes this terminal for the startup header.
func (m Model) welcomeCard() welcomeCard {
	worker := m.footerWorker()
	if worker == "local worker" {
		worker = "this machine"
	}
	return welcomeCard{
		version: m.version,
		cwd:     shortPath(MustGetwd()),
		model:   m.modelLabel,
		worker:  worker,
		perms:   permissions.NormalizeMode(m.Prefs.PermissionsMode),
	}
}

// renderWelcomeBanner is the startup header when only the version is known.
func renderWelcomeBanner(version string) string {
	return renderWelcomeCard(welcomeCard{version: version, cwd: shortPath(MustGetwd())}, 80)
}

// renderWelcomeCard draws the startup header: "✻ muxd (version)", the
// folder, the model, permissions and worker, then a few commands to try.
// Every line is cut to the width.
func renderWelcomeCard(c welcomeCard, width int) string {
	if width <= 0 {
		width = 80
	}
	intro := "To get started, describe a task or try one of these commands:"
	if width < len(intro)+gutterWidth {
		intro = "Describe a task, or try a command:"
	}
	lines := append(welcomeHeader(c), "", gutterPad+mutedStyle.Render(intro), "")
	lines = append(lines, starterLines(width)...)
	for i, l := range lines {
		lines[i] = TruncateToWidth(l, width)
	}
	return strings.Join(lines, "\n")
}

func welcomeHeader(c welcomeCard) []string {
	v := c.version
	if v != "" && v[0] >= '0' && v[0] <= '9' {
		v = "v" + v
	}
	title := accentBoldStyle.Render(glyphMark) + " " + textStyle.Bold(true).Render("muxd")
	if v != "" {
		title += " " + dimStyle.Render("("+v+")")
	}
	lines := []string{title}
	if c.cwd != "" {
		lines = append(lines, "  "+dimStyle.Render(c.cwd))
	}
	var facts []string
	if c.model != "" {
		facts = append(facts, dimStyle.Render("model: ")+accentStyle.Render(c.model))
	}
	if c.perms != "" {
		facts = append(facts, dimStyle.Render("permissions: ")+permStyle(c.perms).Render(c.perms))
	}
	if c.worker != "" {
		facts = append(facts, dimStyle.Render("worker: ")+mutedStyle.Render(c.worker))
	}
	if len(facts) > 0 {
		lines = append(lines, "  "+strings.Join(facts, footerSep))
	}
	return lines
}

// permStyle colours a permission mode by how much it allows.
func permStyle(mode string) lipgloss.Style {
	switch mode {
	case permissions.ModeFullAuto:
		return lipgloss.NewStyle().Foreground(colYolo).Bold(true)
	case permissions.ModeAcceptEdits:
		return okStyle
	}
	return mutedStyle
}

// starterLines lists the starter commands with their descriptions.
func starterLines(width int) []string {
	var out []string
	for _, name := range starterCommands {
		c, ok := domain.FindCommand(name)
		if !ok {
			continue
		}
		line := "  " + textStyle.Render(padRight(c.Name, 13))
		if width >= 40 {
			line += dimStyle.Render(c.Description)
		}
		out = append(out, line)
	}
	return out
}

// startupMark is muxd's own block-letter wordmark, drawn dim in the empty
// screen until the first message.
var startupMark = []string{
	"▄▄▄▄▄  ▄   ▄  ▄   ▄  ▄▄▄▄ ",
	"█ █ █  █   █   ▀▄▀   █   █",
	"█ █ █  ▀▄▄▄▀  ▄▀ ▀▄  █▄▄▄▀",
}

// overlayStartupMark centres the wordmark in the blank rows below the
// startup header. It leaves content alone when there is not enough room.
func overlayStartupMark(content string, width int) string {
	lines := strings.Split(content, "\n")
	last := -1
	for i, l := range lines {
		if strings.TrimSpace(ansiStrip(l)) != "" {
			last = i
		}
	}
	markW := lipgloss.Width(startupMark[0])
	free := len(lines) - last - 1
	if free < len(startupMark)+4 || width < markW+4 {
		return content
	}
	top := last + 1 + (free-len(startupMark))/2
	pad := strings.Repeat(" ", (width-markW)/2)
	for i, row := range startupMark {
		lines[top+i] = pad + markStyle.Render(row)
	}
	return strings.Join(lines, "\n")
}

// showStartupMark reports whether the empty-screen wordmark is drawn.
// Without colour the mark cannot be dimmed, so it is left out rather than
// drawn as a loud block of letters.
func (m Model) showStartupMark() bool {
	return len(m.messages) == 0 && !m.resuming && !m.turnActive && m.pendingWork == "" && m.Session != nil &&
		lipgloss.ColorProfile() != termenv.Ascii
}
