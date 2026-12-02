// Copyright (c) 2026 muxd.sh by Bata Labs
// SPDX-License-Identifier: MIT

package tui

import (
	"fmt"
	"strings"

	"github.com/charmbracelet/bubbles/spinner"
	tea "github.com/charmbracelet/bubbletea"
)

func (m Model) handleWindowSize(msg tea.WindowSizeMsg) (tea.Model, tea.Cmd) {
	m.width = msg.Width
	m.height = msg.Height
	// Use a conservative estimate here; View() will fine-tune dynamically.
	viewportHeight := m.height - 6
	if viewportHeight < 1 {
		viewportHeight = 1
	}
	pw := computePaneWidths(m.width, m.rightPaneState)
	chatWidth := pw.chat
	if chatWidth < 1 {
		chatWidth = 1
	}
	if !m.chatViewport.ready {
		m.chatViewport.Init(chatWidth, viewportHeight)
	} else {
		m.chatViewport.SetSize(chatWidth, viewportHeight)
	}
	// Forward to viewport so it updates its internal layout.
	cv, cmd := m.chatViewport.Update(msg)
	m.chatViewport = *cv
	return m, cmd
}

// handleKeyMsg scrolls the chat viewport where needed and dispatches the key.
func (m Model) handleKeyMsg(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	// Typing shows the cursor straight away, as terminals do.
	m.cursorOff = false
	// Forward page-up/page-down to the chat viewport for scrolling.
	switch msg.Type {
	case tea.KeyPgUp, tea.KeyPgDown:
		cv, cmd := m.chatViewport.Update(msg)
		m.chatViewport = *cv
		return m, cmd
	}
	// Auto-scroll to bottom only on actual input.
	// Don't scroll on modifier key releases, arrows, Shift, etc.
	if !m.chatViewport.IsAtBottom() {
		shouldScroll := false
		switch msg.Type {
		case tea.KeyEnter, tea.KeyBackspace, tea.KeyDelete, tea.KeySpace:
			shouldScroll = true
		case tea.KeyRunes:
			// Only scroll on printable characters, not control chars (Ctrl sends \x00).
			shouldScroll = len(msg.Runes) > 0 && msg.Runes[0] > 0x1F
		}
		if shouldScroll {
			m.chatViewport.ScrollToBottom()
		}
	}
	return m.handleKey(msg)
}

func (m Model) handleMouse(msg tea.MouseMsg) (tea.Model, tea.Cmd) {
	// Left-click on the right pane: hit-test for a file row and scroll chat to it,
	// or hit-test for a todo row and cycle its status.
	if next, ok := m.handleMenuMouse(msg); ok {
		return next, nil
	}
	if msg.Action == tea.MouseActionPress && msg.Button == tea.MouseButtonLeft && m.pillHit(msg.X, msg.Y) {
		m.chatViewport.ScrollToBottom()
		return m, nil
	}
	if next, cmd, ok := m.handleSelectionMouse(msg); ok {
		return next, cmd
	}
	if msg.Action == tea.MouseActionPress && msg.Button == tea.MouseButtonLeft {
		pw := computePaneWidths(m.width, m.rightPaneState)
		rightStart := pw.chat
		if pw.right > 0 && msg.X >= rightStart {
			if path := m.rightPaneFileHitTest(msg.Y); path != "" {
				if idx, ok := m.filePathToBlockIdx[path]; ok {
					m.chatViewport.ScrollToBlock(idx)
				}
				return m, nil
			}
			if idx := m.rightPaneTodoHitTest(msg.Y); idx >= 0 && idx < len(m.todosCache) {
				// Update the local cache only. The next todo_write or todo_read
				// from the agent will resync the cache with the server's state.
				m.todosCache[idx].Status = toggleTodoStatus(m.todosCache[idx].Status)
				return m, nil
			}
		}
	}
	// Only forward wheel events to viewport for scrolling.
	// Other mouse events (click, release, motion) are left to the terminal
	// so Shift+click text selection works without interference.
	if msg.Button == tea.MouseButtonWheelUp || msg.Button == tea.MouseButtonWheelDown {
		cv, cmd := m.chatViewport.Update(msg)
		m.chatViewport = *cv
		return m, cmd
	}
	return m, nil
}

func (m Model) handleEnterDebounce(msg enterDebounceMsg) (tea.Model, tea.Cmd) {
	if !m.enterPending || msg.seq != m.enterSeq {
		return m, nil
	}
	m.enterPending = false
	m.flushInputBuf()
	return m.handleEnterConfirmed()
}

func (m Model) handleInputFlush() (tea.Model, tea.Cmd) {
	m.inputBufTickPending = false
	if len(m.inputBuf) > 0 {
		m.insertInputAtCursor(string(m.inputBuf))
		m.inputBuf = m.inputBuf[:0]
		m.resetHistory()
		m.refreshAtCompletions()
	}
	return m, nil
}

func (m Model) handleThinkingDelta(msg ThinkingDeltaMsg) (tea.Model, tea.Cmd) {
	m.thinkingBuf += msg.Text
	if m.thinkingDisplay {
		return m, m.flushThinkingContent()
	}
	return m, nil
}

func (m Model) handleStreamDelta(msg StreamDeltaMsg) (tea.Model, tea.Cmd) {
	m.streaming = true
	// Strip leading newlines at start of response to keep bullet on same line as text.
	if m.streamFlushedLen == 0 && m.streamBuf == "" {
		msg.Text = strings.TrimLeft(msg.Text, "\n\r")
	}
	m.streamBuf += msg.Text
	return m, m.flushStreamContent()
}

func (m Model) handleTitled(msg TitledMsg) (tea.Model, tea.Cmd) {
	m.Session.Title = msg.Title
	m.Session.Tags = msg.Tags
	m.titled = true
	return m, nil
}

func (m Model) handleHubSync(msg HubSyncMsg) (tea.Model, tea.Cmd) {
	text := fmt.Sprintf("[hub] synced %d memory facts", msg.Count)
	return m, PrintToScrollback(HubStyle.Render(text))
}

func (m Model) handleConsultResponse(msg ConsultResponseMsg) (tea.Model, tea.Cmd) {
	formatted := FormatConsultResponse(msg.Model, msg.Text, m.chatWidth())
	return m, PrintToScrollback(formatted)
}

func (m Model) handlePipelineProgress(msg PipelineProgressMsg) (tea.Model, tea.Cmd) {
	spinnerFrame := m.spinner.View()
	rendered := RenderPipelineDAGWithSpinner(msg.Results, msg.Deps, m.width, spinnerFrame)
	// Check if all tasks are terminal (done/failed/skipped)
	allDone := true
	for _, r := range msg.Results {
		if r.Status == "running" || r.Status == "pending" {
			allDone = false
			break
		}
	}
	switch {
	case allDone:
		// Final render without spinner
		m.pipelineActive = false
		m.pipelineResults = nil
		m.pipelineDeps = nil
		final := RenderPipelineDAGWithSpinner(msg.Results, msg.Deps, m.width, "")
		m.chatViewport.ReplaceBlock(m.pipelineBlockIdx, final)
	case m.pipelineActive:
		// Subsequent update: replace at tracked index
		m.pipelineResults = msg.Results
		m.pipelineDeps = msg.Deps
		m.chatViewport.ReplaceBlock(m.pipelineBlockIdx, rendered)
	default:
		// First update: append and record block index
		m.pipelineActive = true
		m.pipelineBlockIdx = m.chatViewport.BlockCount()
		m.pipelineResults = msg.Results
		m.pipelineDeps = msg.Deps
		m.chatViewport.Append(rendered)
		return m, m.spinner.Tick
	}
	return m, nil
}

// handleHistoryBatch prints a resumed session's history, unless the user
// switched sessions while it was loading.
func (m Model) handleHistoryBatch(msg historyBatchMsg) (tea.Model, tea.Cmd) {
	if msg.sessionID != m.currentSessionID() {
		return m, nil
	}
	var historyCmd tea.Cmd
	if len(msg.lines) > 0 {
		historyCmd = PrintToScrollback(strings.Join(msg.lines, "\n\n"))
	}
	return m.handleHistoryLoaded(msg.msgs), historyCmd
}

func (m Model) handleSessionPicker(msg SessionPickerMsg) (tea.Model, tea.Cmd) {
	if msg.Err != nil {
		return m, PrintToScrollback(m.renderError("Failed to load sessions: " + msg.Err.Error()))
	}
	if len(msg.Sessions) == 0 {
		return m, PrintToScrollback(FooterMeta.Render("No sessions found for this project."))
	}
	m.picker = NewSessionPicker(msg.Sessions)
	return m, nil
}

func (m Model) handleNodePicker(msg NodePickerMsg) (tea.Model, tea.Cmd) {
	if msg.Err != nil {
		return m, PrintToScrollback(m.renderError("Failed to load workers: " + msg.Err.Error()))
	}
	if len(msg.Nodes) == 0 {
		if m.hubAccount {
			return m, PrintToScrollback(FooterMeta.Render("No workers are assigned to this account."))
		}
		return m, PrintToScrollback(FooterMeta.Render("No workers registered with the Hub."))
	}
	m.nodePicker = NewNodePicker(msg.Nodes)
	m.nodePicker.account = m.hubAccount
	return m, nil
}

func (m Model) handleAccountModels(msg accountModelsMsg) (tea.Model, tea.Cmd) {
	if m.accountPicker == nil || msg.worker.ID != m.accountPicker.worker.ID {
		return m, nil
	}
	m.accountPicker.loading = false
	m.accountPicker.choices = msg.choices
	if msg.err != nil {
		m.accountPicker.errorText = msg.err.Error()
	}
	return m, nil
}

// handleSpinnerTick animates a live pipeline. The spinner rejects ticks
// from older chains (returning no command), so only one chain runs.
func (m Model) handleSpinnerTick(msg spinner.TickMsg) (tea.Model, tea.Cmd) {
	if !m.turnActive || !m.pipelineActive {
		return m, nil
	}
	var cmd tea.Cmd
	m.spinner, cmd = m.spinner.Update(msg)
	// Re-render pipeline block with new spinner frame
	if cmd != nil && m.pipelineResults != nil {
		rendered := RenderPipelineDAGWithSpinner(m.pipelineResults, m.pipelineDeps, m.width, m.spinner.View())
		m.chatViewport.ReplaceBlock(m.pipelineBlockIdx, rendered)
	}
	return m, cmd
}

func (m Model) handleThinkTick(msg thinkTickMsg) (tea.Model, tea.Cmd) {
	if !m.turnActive || msg.gen != m.thinkGen {
		return m, nil
	}
	m.workTick++
	return m, thinkTickCmd(m.thinkGen)
}

func (m Model) handleBgSpinTick() (tea.Model, tea.Cmd) {
	if len(m.bgRunningJobs) == 0 {
		return m, nil
	}
	m.bgSpinFrame = (m.bgSpinFrame + 1) % len(bgSpinFrames)
	return m, bgSpinTickCmd()
}

func (m Model) handlePickerProgressTick() (tea.Model, tea.Cmd) {
	active := false
	if m.remoteFilePicker != nil && m.remoteFilePicker.loading {
		active = true
		m.remoteFilePicker.loadingFrame = (m.remoteFilePicker.loadingFrame + 1) % len(bgSpinFrames)
	}
	if m.localTransferPicker != nil && m.localTransferPicker.loading {
		active = true
		m.localTransferPicker.loadingFrame = (m.localTransferPicker.loadingFrame + 1) % len(bgSpinFrames)
	}
	if active {
		return m, pickerProgressTickCmd()
	}
	return m, nil
}
