// Copyright (c) 2026 muxd.sh by Bata Labs
// SPDX-License-Identifier: MIT

package tui

import (
	"fmt"
	"strings"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/batalabs/muxd/internal/daemon"
)

// contextWarnLeft is the context-left percentage below which muxd warns once.
const contextWarnLeft = 15

// renderWarning draws a "⚠" warning line in bold yellow, wrapped to width.
func renderWarning(text string, width int) string {
	lines := WrapWords(text, max(20, width-2))
	for i, l := range lines {
		prefix := "  "
		if i == 0 {
			prefix = glyphWarn + " "
		}
		lines[i] = warnLineStyle.Render(prefix + l)
	}
	return strings.Join(lines, "\n")
}

// warn prints a warning line and counts it for the status line.
func (m Model) warn(text string) (Model, tea.Cmd) {
	m.warnings++
	return m, PrintToScrollback(renderWarning(text, m.chatWidth()))
}

// handleRetrying shows the provider retry in the working line and as a
// warning in the transcript.
func (m Model) handleRetrying(msg RetryingMsg) (tea.Model, tea.Cmd) {
	m.toolStatus = msg.Message
	m.appendRuntimeLog("retrying: " + msg.Message)
	text := strings.TrimSpace(msg.Message)
	if text == "" {
		text = "The provider asked muxd to slow down"
	}
	if msg.WaitMs > 0 {
		text += fmt.Sprintf(" — retrying in %.0fs", float64(msg.WaitMs)/1000)
	}
	if msg.Attempt > 0 {
		text += fmt.Sprintf(" (attempt %d)", msg.Attempt)
	}
	return m.warn(text)
}

// checkContextWarning warns once when the context window is nearly full,
// and re-arms after compaction frees room.
func (m Model) checkContextWarning() (Model, tea.Cmd) {
	left := m.contextLeft()
	switch {
	case left < 0:
		return m, nil
	case left >= 2*contextWarnLeft:
		m.contextWarned = false
		return m, nil
	case left < contextWarnLeft && !m.contextWarned:
		m.contextWarned = true
		return m.warn(fmt.Sprintf("Context is %d%% full. muxd compacts older messages automatically; /new starts a fresh session.", 100-left))
	}
	return m, nil
}

// askSendFailedMsg reports that an answer to the agent could not be sent.
type askSendFailedMsg struct {
	askID  string
	prompt string
	err    error
}

// SendAskResponseCmd sends the user's answer to the daemon for a pending
// ask_user. A failure comes back as askSendFailedMsg so it can be shown in
// the UI instead of being written over the screen.
func SendAskResponseCmd(d *daemon.DaemonClient, sessionID, askID, prompt, answer string) tea.Cmd {
	return func() tea.Msg {
		if d == nil {
			return nil
		}
		if err := d.SendAskResponse(sessionID, askID, answer); err != nil {
			return askSendFailedMsg{askID: askID, prompt: prompt, err: err}
		}
		return nil
	}
}

// handleAskSendFailed reopens the question so the user can answer again,
// and explains what went wrong.
func (m Model) handleAskSendFailed(msg askSendFailedMsg) (tea.Model, tea.Cmd) {
	m.turnActive = false
	m.runningTools = nil
	m.pendingAsk = true
	m.pendingAskID = msg.askID
	m.askPrompt = msg.prompt
	m.permChoice = 0
	m.appendRuntimeLog("ask_response failed: " + msg.err.Error())
	return m, PrintToScrollback(m.renderError("Could not send your answer to the worker: " + msg.err.Error() + ". Answer again, or press Esc to cancel."))
}
