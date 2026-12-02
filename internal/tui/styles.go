// Copyright (c) 2026 muxd.sh by Bata Labs
// SPDX-License-Identifier: MIT

package tui

import "github.com/charmbracelet/lipgloss"

// Palette, matching the web dashboard (Cove kit): calm neutral grays with the
// muxd logo purple as the only accent. lipgloss downgrades these to the
// terminal's color depth.
var (
	colText         = lipgloss.Color("#ECECEE")
	colBody         = lipgloss.Color("#D6D7DA")
	colMuted        = lipgloss.Color("#9A9CA3")
	colDim          = lipgloss.Color("#6E7178")
	colGhost        = lipgloss.Color("#B4B6BD") // suggestion text: lighter than muted, still not typed text
	colLine         = lipgloss.Color("#34373D")
	colAccent       = lipgloss.Color("#B08AE0")
	colAccentStrong = lipgloss.Color("#874DB1")
	colOK           = lipgloss.Color("#4ADE80")
	colBad          = lipgloss.Color("#F87171")
	colWarn         = lipgloss.Color("#FB923C")
	colInfo         = lipgloss.Color("#38BDF8")
)

var (
	WelcomeStyle  = lipgloss.NewStyle().Foreground(colAccent)
	UserIconStyle = lipgloss.NewStyle().Foreground(colDim)
	AsstIconStyle = lipgloss.NewStyle().Foreground(colAccent)
	PromptStyle   = lipgloss.NewStyle().Foreground(colAccent)
	InputStyle    = lipgloss.NewStyle().Foreground(colText)
	CursorStyle   = lipgloss.NewStyle().Foreground(colBody)
	// ThinkingStyle is used for streamed reasoning content: dim and italic so
	// it recedes behind regular assistant text.
	ThinkingStyle = lipgloss.NewStyle().Foreground(colDim).Italic(true)

	FooterHead   = lipgloss.NewStyle().Foreground(colText).Bold(true)
	FooterTokens = lipgloss.NewStyle().Foreground(colAccent)
	FooterMeta   = lipgloss.NewStyle().Foreground(colMuted)
	FooterDim    = lipgloss.NewStyle().Foreground(colDim)

	ErrorLineStyle  = lipgloss.NewStyle().Foreground(colBad)
	BulletStyle     = lipgloss.NewStyle().Foreground(colMuted)
	HeadingStyle    = lipgloss.NewStyle().Foreground(colText).Bold(true)
	CodeGutterStyle = lipgloss.NewStyle().Foreground(colDim)

	ToolNameStyle   = lipgloss.NewStyle().Foreground(colBody).Bold(true)
	ToolInputStyle  = lipgloss.NewStyle().Foreground(colMuted)
	ToolResultStyle = lipgloss.NewStyle().Foreground(colMuted)

	BoldInlineStyle    = lipgloss.NewStyle().Bold(true)
	ItalicInlineStyle  = lipgloss.NewStyle().Italic(true)
	StrikethroughStyle = lipgloss.NewStyle().Strikethrough(true)
	LinkTextStyle      = lipgloss.NewStyle().Foreground(colLink).Underline(true)
	LinkURLStyle       = lipgloss.NewStyle().Foreground(colAccent)
	InlineCodeStyle    = lipgloss.NewStyle().Foreground(colAccent).Background(lipgloss.Color("#221A2E"))
	HrStyle            = lipgloss.NewStyle().Foreground(colLine)
	BlockquoteStyle    = lipgloss.NewStyle().Foreground(colQuote)
	// BlockquoteMarkStyle draws the "> " kept in front of quoted lines.
	BlockquoteMarkStyle = lipgloss.NewStyle().Foreground(colAccentStrong)
	TableBorderStyle    = lipgloss.NewStyle().Foreground(colLine)
	TableHeaderStyle    = lipgloss.NewStyle().Bold(true).Foreground(colText)

	CompletionStyle    = lipgloss.NewStyle().Foreground(colMuted)
	CompletionSelStyle = lipgloss.NewStyle().Foreground(colAccent).Bold(true)

	HubStyle = lipgloss.NewStyle().Foreground(colAccent)

	// Fullscreen zone styles
	HeaderBarStyle  = lipgloss.NewStyle().Foreground(colMuted).Background(lipgloss.Color("#17181C"))
	StatusLineStyle = lipgloss.NewStyle().Foreground(colAccent)

	// Update badge: purple fill, white text.
	UpdateBadgeStyle = lipgloss.NewStyle().Foreground(lipgloss.Color("#FFFFFF")).Background(colAccentStrong).Bold(true)

	// Key hint in the footer and help: accent text, no fill.
	KeyHintStyle = lipgloss.NewStyle().Foreground(colAccent)

	// Right-pane section label: small, uppercase, dim (like the dashboard's labels).
	// The active variant marks running background jobs.
	PaneChipStyle       = lipgloss.NewStyle().Foreground(colDim).Bold(true)
	PaneChipActiveStyle = lipgloss.NewStyle().Foreground(colAccent)

	// Copy mode badge: amber fill so the mode is unmistakable.
	CopyModeStyle = lipgloss.NewStyle().Foreground(lipgloss.Color("#0E0F11")).Background(colWarn).Bold(true)

	// Transfer screen styles
	TransferBadgeActiveStyle = lipgloss.NewStyle().Foreground(lipgloss.Color("#0E0F11")).Background(colInfo).Bold(true).Padding(0, 1)
	TransferBadgeDoneStyle   = lipgloss.NewStyle().Foreground(lipgloss.Color("#0E0F11")).Background(colOK).Bold(true).Padding(0, 1)
	TransferLabelStyle       = lipgloss.NewStyle().Foreground(colMuted)
	TransferValueStyle       = lipgloss.NewStyle().Foreground(colText).Bold(true)
	TransferHintStyle        = lipgloss.NewStyle().Foreground(colDim)
	TransferSuccessStyle     = lipgloss.NewStyle().Foreground(colOK).Bold(true)
	TransferWarnStyle        = lipgloss.NewStyle().Foreground(colWarn).Bold(true)

	// Pane border and title styles
	PaneBorderStyle = lipgloss.NewStyle().
			Border(lipgloss.RoundedBorder()).
			BorderForeground(colLine).
			Padding(0, 1)
	PaneTitleStyle = lipgloss.NewStyle().
			Foreground(colText).
			Bold(true)
)
