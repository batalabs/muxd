// Copyright (c) 2026 muxd.sh by Bata Labs
// SPDX-License-Identifier: MIT

package cliui

import (
	"fmt"
	"io"
	"os"

	"github.com/charmbracelet/lipgloss"
	"github.com/charmbracelet/x/term"
	"github.com/muesli/termenv"
)

// Theme styles command-line output. Every style is plain text when out is
// not a terminal or NO_COLOR is set, so scripts and logs read the same words.
type Theme struct {
	Title, Accent, Muted lipgloss.Style
	// Strong is a value worth noticing, Warn a value that needs action or
	// care, and Mark the purple muxd mark.
	Strong, Warn, Mark lipgloss.Style
}

func New(out io.Writer) Theme {
	renderer := lipgloss.NewRenderer(out)
	file, isFile := out.(*os.File)
	if !isFile || !term.IsTerminal(file.Fd()) || os.Getenv("NO_COLOR") != "" {
		renderer.SetColorProfile(termenv.Ascii)
	}
	return Theme{
		Title:  renderer.NewStyle().Bold(true).Foreground(lipgloss.AdaptiveColor{Light: "24", Dark: "117"}),
		Accent: renderer.NewStyle().Foreground(lipgloss.AdaptiveColor{Light: "25", Dark: "81"}),
		Muted:  renderer.NewStyle().Foreground(lipgloss.AdaptiveColor{Light: "238", Dark: "250"}),
		Strong: renderer.NewStyle().Bold(true),
		Warn:   renderer.NewStyle().Bold(true).Foreground(lipgloss.AdaptiveColor{Light: "130", Dark: "214"}),
		Mark:   renderer.NewStyle().Bold(true).Foreground(lipgloss.AdaptiveColor{Light: "97", Dark: "141"}),
	}
}

func (t Theme) Row(out io.Writer, command, description string) {
	fmt.Fprintf(out, "  %s  %s\n", t.Accent.Render(fmt.Sprintf("%-29s", command)), t.Muted.Render(description))
}
