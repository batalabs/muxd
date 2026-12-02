// Copyright (c) 2026 muxd.sh by Bata Labs
// SPDX-License-Identifier: MIT

package tui

import (
	"fmt"
	"strings"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/batalabs/muxd/internal/domain"
)

// flushStreamContent checks whether enough complete paragraphs have
// accumulated in the unflushed portion of streamBuf.
func (m *Model) flushStreamContent() tea.Cmd {
	unflushed := m.streamBuf[m.streamFlushedLen:]
	n := FindSafeFlushPoint(unflushed)
	if n == 0 {
		return nil
	}

	contentWidth := max(20, m.chatWidth()-4)
	text := unflushed[:n]
	lines := RenderAssistantLines(text, contentWidth-2)

	var b strings.Builder
	for i, line := range lines {
		if i > 0 {
			b.WriteString("\n")
		}
		if i == 0 && m.streamFlushedLen == 0 {
			b.WriteString(AsstIconStyle.Render(glyphDot+" ") + line)
		} else {
			b.WriteString("  " + line)
		}
	}

	m.streamFlushedLen += n
	return PrintToScrollback(b.String())
}

// flushThinkingContent pushes paragraph-boundary thinking content to scrollback,
// styled dim/italic and prefixed with a small label.
func (m *Model) flushThinkingContent() tea.Cmd {
	unflushed := m.thinkingBuf[m.thinkingFlushedLen:]
	n := findThinkingFlushPoint(unflushed)
	if n == 0 {
		return nil
	}

	text := renderThinking(unflushed[:n], max(20, m.chatWidth()-2), m.thinkingFlushedLen == 0)
	m.thinkingFlushedLen += n
	return func() tea.Msg {
		return AppendViewMsg{Text: text}
	}
}

func (m Model) handleStreamDone(msg StreamDoneMsg) (tea.Model, tea.Cmd) {
	if msg.Err != nil {
		m.turnActive = false
		m.runningTools = nil
		m.turnCurrentTool = ""
		m.streaming = false
		m.streamBuf = ""
		m.streamFlushedLen = 0
		m.appendRuntimeLog("stream_error: " + msg.Err.Error())

		// Auto-recover: create a new session and retry the submit.
		if strings.Contains(msg.Err.Error(), "session not found") || strings.Contains(msg.Err.Error(), "no rows in result set") {
			if m.Daemon != nil && m.lastSubmitText != "" {
				return m.recoverSession(msg.Err)
			}
			return m, PrintToScrollback(m.sessionLostError(msg.Err))
		}

		return m, PrintToScrollback(m.renderTurnError(msg.Err))
	}

	// Update token counts
	m.inputTokens += msg.InputTokens
	m.outputTokens += msg.OutputTokens
	m.lastInputTokens = msg.InputTokens
	m.lastOutputTokens = msg.OutputTokens
	m.tokenSamples = append(m.tokenSamples, m.inputTokens)
	if len(m.tokenSamples) > 32 {
		m.tokenSamples = m.tokenSamples[len(m.tokenSamples)-32:]
	}
	m.cacheCreationInputTokens += msg.CacheCreationInputTokens
	m.cacheReadInputTokens += msg.CacheReadInputTokens
	m.lastCacheCreationInputTokens = msg.CacheCreationInputTokens
	m.lastCacheReadInputTokens = msg.CacheReadInputTokens
	m.appendRuntimeLog(fmt.Sprintf(
		"stream_done: stop=%s in=%d out=%d cache_create=%d cache_read=%d",
		msg.StopReason,
		msg.InputTokens,
		msg.OutputTokens,
		msg.CacheCreationInputTokens,
		msg.CacheReadInputTokens,
	))

	// Flush any remaining streamed content to viewport before clearing.
	// Use the full streamBuf as a raw assistant message for reflow on resize.
	var cmd tea.Cmd
	if m.streamBuf != "" {
		unflushed := m.streamBuf[m.streamFlushedLen:]
		if strings.TrimSpace(unflushed) != "" {
			contentWidth := max(20, m.chatWidth()-4)
			lines := RenderAssistantLines(unflushed, contentWidth-2)
			var b strings.Builder
			for i, line := range lines {
				if i > 0 {
					b.WriteString("\n")
				}
				if i == 0 && m.streamFlushedLen == 0 {
					b.WriteString(AsstIconStyle.Render(glyphDot+" ") + line)
				} else {
					b.WriteString("  " + line)
				}
			}
			// A reply drawn as one block re-renders from its message on
			// resize. The tail of a reply flushed in parts is plain text like
			// the parts before it; the full message would repeat them.
			view := AppendViewMsg{Text: stripTrailingBlankLines(b.String())}
			if m.streamFlushedLen == 0 {
				view.Raw = domain.TranscriptMessage{Role: "assistant", Content: m.streamBuf}
			}
			cmd = func() tea.Msg { return view }
		}
	}

	// Reset streaming state for next API call in the agent loop
	m.streaming = false
	m.streamBuf = ""
	m.streamFlushedLen = 0
	m.thinkingBuf = ""
	m.thinkingFlushedLen = 0
	m.toolStatus = "Thinking..."

	m, warnCmd := m.checkContextWarning()
	// Sequence keeps the warning after the reply it refers to.
	return m, tea.Sequence(cmd, warnCmd)
}

// sessionRecoveredMsg reports the session created to replace one the worker lost.
type sessionRecoveredMsg struct {
	fromID  string // the lost session
	cause   error  // the stream error that reported the loss
	session *domain.Session
	err     error
}

// recoverSession creates a new session off the Update loop after the worker
// lost the current one; handleSessionRecovered resubmits the last message.
func (m Model) recoverSession(cause error) (tea.Model, tea.Cmd) {
	d, cwd, modelID, fromID := m.Daemon, MustGetwd(), m.modelID, m.currentSessionID()
	m.pendingWork = "Recovering the session…"
	return m, func() tea.Msg {
		msg := sessionRecoveredMsg{fromID: fromID, cause: cause}
		sessionID, err := d.CreateSession(cwd, modelID)
		if err != nil {
			msg.err = err
			return msg
		}
		msg.session, msg.err = d.GetSession(sessionID)
		return msg
	}
}

// handleSessionRecovered switches to the replacement session and resubmits,
// unless the user opened another session or started a turn meanwhile.
func (m Model) handleSessionRecovered(msg sessionRecoveredMsg) (tea.Model, tea.Cmd) {
	m.pendingWork = ""
	if msg.fromID != m.currentSessionID() || m.turnActive {
		return m, nil
	}
	if msg.err != nil {
		m.appendRuntimeLog("session_recovery_failed: " + msg.err.Error())
		return m, PrintToScrollback(m.sessionLostError(msg.cause))
	}
	sessionID := msg.session.ID
	m.appendRuntimeLog("session_recovery: new session " + sessionID)
	m.Session = msg.session
	m.messages = nil
	m.inputTokens = 0
	m.outputTokens = 0
	m.titled = false
	notice := WelcomeStyle.Render("Session recovered — created new session " + sessionID[:8] + ".")
	m.turnActive = true
	tick := m.startThinkTick()
	return m, tea.Batch(
		PrintToScrollback(notice),
		StreamViaDaemon(m.Daemon, m.Session.ID, m.lastSubmitText, m.lastSubmitImages, string(m.chatMode)),
		tick,
	)
}

// sessionLostError explains a stream error caused by the worker losing the session.
func (m Model) sessionLostError(cause error) string {
	return m.renderError("Error: " + cause.Error() + "\nhint: session may have been lost. Use /new to start a new session.")
}
