// Copyright (c) 2026 muxd.sh by Bata Labs
// SPDX-License-Identifier: MIT

package tui

import (
	"fmt"
	"strings"
)

// SpinnerPicker is an interactive overlay for selecting spinner style.
type SpinnerPicker struct {
	styles      []string
	selectedIdx int
	active      bool
}

func NewSpinnerPicker(current string) *SpinnerPicker {
	styles := spinnerStyleNames()
	selected := 0
	for i, s := range styles {
		if s == current {
			selected = i
			break
		}
	}
	return &SpinnerPicker{styles: styles, selectedIdx: selected, active: true}
}

func (p *SpinnerPicker) IsActive() bool { return p != nil && p.active }
func (p *SpinnerPicker) Dismiss()       { p.active = false }
func (p *SpinnerPicker) MoveUp() {
	if p.selectedIdx > 0 {
		p.selectedIdx--
	}
}
func (p *SpinnerPicker) MoveDown() {
	if p.selectedIdx < len(p.styles)-1 {
		p.selectedIdx++
	}
}
func (p *SpinnerPicker) Selected() string {
	if p.selectedIdx < 0 || p.selectedIdx >= len(p.styles) {
		return "mini-dot"
	}
	return p.styles[p.selectedIdx]
}

func (p *SpinnerPicker) View(width int) string {
	_ = width
	var b strings.Builder
	b.WriteString(FooterHead.Render("Spinner Picker"))
	b.WriteString("\n")
	b.WriteString(FooterMeta.Render("  Up/Down=navigate  Enter=select  Esc=cancel"))
	b.WriteString("\n\n")
	for i, name := range p.styles {
		previewFrames := spinnerByName(name).Frames
		preview := ""
		if len(previewFrames) > 0 {
			preview = strings.Join(previewFrames[:min(3, len(previewFrames))], " ")
		}
		line := fmt.Sprintf("  %-12s %s", name, preview)
		if i == p.selectedIdx {
			b.WriteString(CompletionSelStyle.Render("> " + strings.TrimLeft(line, " ")))
		} else {
			b.WriteString(FooterMeta.Render(line))
		}
		b.WriteString("\n")
	}
	return b.String()
}
