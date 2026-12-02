// Copyright (c) 2026 muxd.sh by Bata Labs
// SPDX-License-Identifier: MIT

package tui

import (
	tea "github.com/charmbracelet/bubbletea"
)

// suggestionMsg carries the worker's suggested follow-up for the turn that
// was current when it was requested (gen).
type suggestionMsg struct {
	gen       int
	sessionID string
	text      string
}

// suggestFetcher is the worker call behind follow-up suggestions; tests
// replace it.
var suggestFetcher = func(m Model, sessionID string) (string, error) {
	return m.Daemon.SuggestFollowUp(sessionID)
}

// requestSuggestion starts a new suggestion round after a finished turn and
// returns the command that asks the worker for one. It returns nil when
// suggestions are off or there is no worker session.
func (m Model) requestSuggestion() (Model, tea.Cmd) {
	m.suggestGen++
	m.suggestion = ""
	if m.Prefs.HideSuggestions || m.Daemon == nil || m.Session == nil {
		return m, nil
	}
	gen, sessionID, snapshot := m.suggestGen, m.Session.ID, m
	return m, func() tea.Msg {
		text, err := suggestFetcher(snapshot, sessionID)
		if err != nil {
			return nil
		}
		return suggestionMsg{gen: gen, sessionID: sessionID, text: sanitizeText(text)}
	}
}

// handleSuggestion shows a suggestion unless the user moved on: a newer
// turn, another session, a running turn, a question, or text already in
// the prompt.
func (m Model) handleSuggestion(msg suggestionMsg) (tea.Model, tea.Cmd) {
	if msg.gen != m.suggestGen || msg.sessionID != m.currentSessionID() || m.turnActive || m.pendingAsk || m.input != "" {
		return m, nil
	}
	m.suggestion = msg.text
	return m, nil
}

// suggestionVisible reports whether the ghost suggestion is showing.
func (m Model) suggestionVisible() bool {
	return m.suggestion != "" && m.input == "" && len(m.inputBuf) == 0 &&
		!m.turnActive && !m.pendingAsk && !m.commandBarActive && !m.Prefs.HideSuggestions
}

// handleSuggestionKey lets Tab accept the ghost suggestion and Esc dismiss
// it; any other key dismisses it and is handled normally. It reports
// whether it consumed the key.
func (m Model) handleSuggestionKey(msg tea.KeyMsg) (Model, bool) {
	if !m.suggestionVisible() {
		return m, false
	}
	switch msg.Type {
	case tea.KeyTab:
		m.setInput(m.suggestion)
		m.suggestion = ""
		return m, true
	case tea.KeyEsc:
		m.suggestion = ""
		return m, true
	case tea.KeyEnter, tea.KeyUp, tea.KeyDown, tea.KeyCtrlC, tea.KeyCtrlO:
		return m, false
	}
	m.suggestion = ""
	return m, false
}
