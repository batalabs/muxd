// Copyright (c) 2026 muxd.sh by Bata Labs
// SPDX-License-Identifier: MIT

package tui

import "strings"

// commandBarComplete cycles through completion candidates that match the
// current command bar input. Each call advances to the next candidate.
func (m Model) commandBarComplete() Model {
	// Prefix the input with "/" so ComputeCompletions treats it as a slash command.
	candidates := ComputeCompletions("/"+m.commandBarInput, nil)
	if len(candidates) == 0 {
		return m
	}
	if m.commandBarCompletionIdx >= len(candidates) {
		m.commandBarCompletionIdx = 0
	}
	chosen := candidates[m.commandBarCompletionIdx]
	// Strip the leading "/" that ComputeCompletions adds back.
	m.commandBarInput = strings.TrimPrefix(chosen, "/")
	m.commandBarCompletionIdx++
	return m
}

// openCommandBar enters command-bar mode with an empty input.
func openCommandBar(m Model) Model {
	m.commandBarActive = true
	m.commandBarInput = ""
	m.commandBarHistoryIdx = -1
	m.commandBarCompletionIdx = 0
	return m
}

// closeCommandBar exits command-bar mode and clears its state.
func closeCommandBar(m Model) Model {
	m.commandBarActive = false
	m.commandBarInput = ""
	m.commandBarHistoryIdx = -1
	m.commandBarCompletionIdx = 0
	return m
}

// renderCommandBar renders the command bar at the bottom of the screen.
// Returns an empty string when inactive.
func (m Model) renderCommandBar(width int) string {
	if !m.commandBarActive {
		return ""
	}
	prefix := PromptStyle.Render(":")
	return prefix + " " + InputStyle.Render(m.commandBarInput) + CursorStyle.Render("█")
}

// commandBarSubmit runs the bar's current input as if it were a slash command.
// Returns the updated model and the slash command string to execute. Adds the
// raw input to history and resets the bar.
func commandBarSubmit(m Model) (Model, string) {
	raw := strings.TrimSpace(m.commandBarInput)
	cmd := raw
	if !strings.HasPrefix(cmd, "/") {
		cmd = "/" + cmd
	}
	if raw != "" {
		m.commandBarHistory = append(m.commandBarHistory, raw)
	}
	m = closeCommandBar(m)
	return m, cmd
}
