// Copyright (c) 2026 muxd.sh by Bata Labs
// SPDX-License-Identifier: MIT

package tui

import (
	"github.com/charmbracelet/lipgloss"
	"github.com/charmbracelet/x/ansi"
)

// Glyphs shared by the transcript, the live area and the input box. They are
// all single-cell characters that Windows Terminal's default fonts draw.
const (
	glyphBullet   = "●"
	glyphResult   = "⎿"
	glyphMark     = "✻"
	glyphPrompt   = ">"
	glyphFail     = "✗"
	glyphTodo     = "☐"
	glyphTodoDone = "☒"
	glyphTodoNow  = "◐"
	glyphEllipsis = "…"
	glyphDot      = "•"
	glyphChevron  = "›"
	glyphOpenDot  = "◦"
	glyphWarn     = "⚠"
)

// resultIndent is the prefix of the line under a tool call: "  ⎿  ".
const resultIndent = "  " + glyphResult + "  "

// resultPad indents continuation lines so they line up with the text after
// resultIndent.
const resultPad = "     "

var (
	colAddBg = lipgloss.Color("#183D27")
	colDelBg = lipgloss.Color("#4A1D1F")
	// colEmph colours **bold** text, colLink links, colQuote blockquotes.
	colEmph = lipgloss.Color("#E2A8F0")
	// colDoneDot is the calm marker of a finished step: a muted green.
	colDoneDot = lipgloss.Color("#5E8C6A")
	// colWarnText is the yellow of "⚠" warning lines.
	colWarnText = lipgloss.Color("#F5C451")
	// colCwd, colTitle and colYolo colour the status line's folder, session
	// title and full-auto chip.
	colCwd   = lipgloss.Color("#5FC9C2")
	colTitle = lipgloss.Color("#F0A35E")
	colYolo  = lipgloss.Color("#E07BD8")
	// colShade is the background of the prompt and of sent messages: a
	// slightly lighter grey on dark terminals, a light grey on light ones.
	colShade = lipgloss.AdaptiveColor{Dark: "#26272D", Light: "#ECECF1"}
	colLink  = lipgloss.Color("#7FB4FF")
	colQuote = lipgloss.Color("#D9A0C8")
)

var (
	accentStyle     = lipgloss.NewStyle().Foreground(colAccent)
	accentBoldStyle = lipgloss.NewStyle().Foreground(colAccent).Bold(true)
	textStyle       = lipgloss.NewStyle().Foreground(colText)
	mutedStyle      = lipgloss.NewStyle().Foreground(colMuted)
	dimStyle        = lipgloss.NewStyle().Foreground(colDim)
	okStyle         = lipgloss.NewStyle().Foreground(colOK)
	badStyle        = lipgloss.NewStyle().Foreground(colBad)
	warnStyle       = lipgloss.NewStyle().Foreground(colWarn)

	userEchoMark = lipgloss.NewStyle().Foreground(colAccent).Bold(true)
	userEchoText = lipgloss.NewStyle().Foreground(colText)

	toolTitleStyle = lipgloss.NewStyle().Foreground(colText).Bold(true)
	toolArgsStyle  = lipgloss.NewStyle().Foreground(colMuted)
	verbStyle      = lipgloss.NewStyle().Foreground(colLink)
	doneDotStyle   = lipgloss.NewStyle().Foreground(colDoneDot)
	warnLineStyle  = lipgloss.NewStyle().Foreground(colWarnText).Bold(true)
	cwdStyle       = lipgloss.NewStyle().Foreground(colCwd)
	titleStyle     = lipgloss.NewStyle().Foreground(colTitle)
	ghostStyle     = lipgloss.NewStyle().Foreground(colGhost).Italic(true)
	markStyle      = lipgloss.NewStyle().Foreground(lipgloss.AdaptiveColor{Dark: "#3E3A48", Light: "#C9C3D6"})

	diffAddLine = lipgloss.NewStyle().Foreground(lipgloss.Color("#B7F0C8")).Background(colAddBg)
	diffDelLine = lipgloss.NewStyle().Foreground(lipgloss.Color("#F6C1C1")).Background(colDelBg)
	diffAddSign = lipgloss.NewStyle().Foreground(colOK).Background(colAddBg)
	diffDelSign = lipgloss.NewStyle().Foreground(colBad).Background(colDelBg)
	diffCtxLine = lipgloss.NewStyle().Foreground(colDim)

	todoDoneStyle = lipgloss.NewStyle().Foreground(colDim).Strikethrough(true)
	todoNowStyle  = lipgloss.NewStyle().Foreground(colAccent).Bold(true)
	todoOpenStyle = lipgloss.NewStyle().Foreground(colBody)
)

// roundedBox is the frame used by the welcome card, the input box and dialogs.
func roundedBox(border lipgloss.Color) lipgloss.Style {
	return lipgloss.NewStyle().
		Border(lipgloss.RoundedBorder()).
		BorderForeground(border).
		Padding(0, 1)
}

// doneMarker is the calm bullet in front of a finished step.
func doneMarker() string { return doneDotStyle.Render(glyphDot) }

// shadeStyle puts s on the prompt's shaded background.
func shadeStyle(s lipgloss.Style) lipgloss.Style { return s.Background(colShade) }

// ansiStrip removes escape sequences from s.
func ansiStrip(s string) string { return ansi.Strip(s) }
