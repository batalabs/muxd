// Copyright (c) 2026 muxd.sh by Bata Labs
// SPDX-License-Identifier: MIT

package tui

import (
	"fmt"
	"strconv"
	"strings"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/batalabs/muxd/internal/domain"
)

// sessionStartedMsg reports a session created by /new.
type sessionStartedMsg struct {
	fromID  string // session open when /new ran
	session *domain.Session
	failure string
}

// handleNewCommand starts a fresh session in the current project.
func (m Model) handleNewCommand() (tea.Model, tea.Cmd) {
	cwd := MustGetwd()
	modelID := m.modelID
	if m.hubAccount && m.Session != nil {
		cwd = m.Session.ProjectPath
		modelID = m.accountModel.ID
	}
	d, st, storeModelID := m.Daemon, m.Store, m.modelID
	fromID := m.currentSessionID()
	m.pendingWork = "Starting a new session…"
	return m, func() tea.Msg {
		msg := sessionStartedMsg{fromID: fromID}
		if d != nil {
			sessionID, err := d.CreateSession(cwd, modelID)
			if err != nil {
				msg.failure = "Failed to create session: " + err.Error()
				return msg
			}
			sess, err := d.GetSession(sessionID)
			if err != nil {
				msg.failure = "Failed to get session: " + err.Error()
				return msg
			}
			msg.session = sess
			return msg
		}
		sess, err := st.CreateSession(cwd, storeModelID)
		if err != nil {
			msg.failure = "Failed to create session: " + err.Error()
			return msg
		}
		msg.session = sess
		return msg
	}
}

// handleSessionStarted switches to the session /new created, unless the user
// opened another session while it was being created.
func (m Model) handleSessionStarted(msg sessionStartedMsg) (tea.Model, tea.Cmd) {
	m.pendingWork = ""
	if msg.fromID != m.currentSessionID() {
		return m, nil
	}
	if msg.failure != "" {
		return m, PrintToScrollback(m.renderError(msg.failure))
	}
	m.Session = msg.session
	m.resetNewSession()
	return m, PrintToScrollback(WelcomeStyle.Render("New session started."))
}

// handleBranchCommand forks the current session, optionally at a message sequence.
func (m Model) handleBranchCommand(parts []string) (tea.Model, tea.Cmd) {
	if m.turnActive {
		return m, PrintToScrollback(m.renderError("Cannot branch while agent is running."))
	}
	atSequence := 0
	if len(parts) >= 3 && parts[1] == "--at" {
		if n, err := strconv.Atoi(parts[2]); err == nil && n > 0 {
			atSequence = n
		} else {
			return m, PrintToScrollback(m.renderError("Usage: /branch [--at N]"))
		}
	}
	sessionID := m.Session.ID
	daemon := m.Daemon
	store := m.Store
	return m, func() tea.Msg {
		if daemon != nil {
			sess, err := daemon.BranchSession(sessionID, atSequence)
			return BranchDoneMsg{Session: sess, Err: err}
		}
		if store != nil {
			sess, err := store.BranchSession(sessionID, atSequence)
			return BranchDoneMsg{Session: sess, Err: err}
		}
		return BranchDoneMsg{Err: fmt.Errorf("no store available")}
	}
}

// sessionResumedMsg reports the session /continue looked up.
type sessionResumedMsg struct {
	fromID   string // session open when /continue ran
	targetID string
	session  *domain.Session
	err      error
}

// handleContinueCommand resumes a session by ID prefix, or opens the picker.
func (m Model) handleContinueCommand(parts []string) (tea.Model, tea.Cmd) {
	if len(parts) < 2 {
		return m.handleSlashCommand("/sessions")
	}
	targetID := parts[1]
	d, st := m.Daemon, m.Store
	fromID := m.currentSessionID()
	m.pendingWork = "Loading session…"
	return m, func() tea.Msg {
		msg := sessionResumedMsg{fromID: fromID, targetID: targetID}
		if d != nil {
			msg.session, msg.err = d.GetSession(targetID)
		} else {
			msg.session, msg.err = st.FindSessionByPrefix(targetID)
		}
		return msg
	}
}

// handleSessionResumed switches to the session /continue found, unless the
// user opened another session while it was being looked up.
func (m Model) handleSessionResumed(msg sessionResumedMsg) (tea.Model, tea.Cmd) {
	m.pendingWork = ""
	if msg.fromID != m.currentSessionID() {
		return m, nil
	}
	if msg.err != nil {
		return m, PrintToScrollback(m.renderError("Session not found: " + msg.targetID))
	}
	sess := msg.session
	m.Session = sess
	m.messages = nil
	m.inputTokens = sess.InputTokens
	m.outputTokens = sess.OutputTokens
	m.lastInputTokens = 0
	m.lastOutputTokens = 0
	m.cacheCreationInputTokens = 0
	m.cacheReadInputTokens = 0
	m.lastCacheCreationInputTokens = 0
	m.lastCacheReadInputTokens = 0
	m.titled = true
	m.history = nil
	m.historyIdx = -1
	m.historyDraft = ""
	m.resuming = true
	return m, m.loadSessionHistory()
}

// handleConsultCommand asks a second model about the conversation.
func (m Model) handleConsultCommand(clean string) (tea.Model, tea.Cmd) {
	question := strings.TrimSpace(strings.TrimPrefix(clean, "/consult"))
	if question == "" {
		// Auto-build from last user+assistant messages in m.messages
		var lastUser, lastAsst string
		for _, msg := range m.messages {
			if msg.Role == "user" && msg.Content != "" {
				lastUser = msg.Content
			} else if msg.Role == "assistant" && msg.Content != "" {
				lastAsst = msg.Content
			}
		}
		if lastUser == "" && lastAsst == "" {
			return m, PrintToScrollback(m.renderError("No conversation to consult about"))
		}
		if lastUser != "" {
			question = "User asked: " + lastUser
		}
		if lastAsst != "" {
			if question != "" {
				question += "\n\nAssistant responded: " + lastAsst
			} else {
				question = "Assistant responded: " + lastAsst
			}
		}
	}
	if m.Daemon == nil {
		return m, PrintToScrollback(m.renderError("Consult requires a worker connection."))
	}
	return m, ConsultCmd(m.Daemon, m.Session.ID, question)
}
