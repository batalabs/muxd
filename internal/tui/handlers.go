// Copyright (c) 2026 muxd.sh by Bata Labs
// SPDX-License-Identifier: MIT

package tui

import (
	"fmt"
	"strings"
	"time"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/batalabs/muxd/internal/diff"
	"github.com/batalabs/muxd/internal/domain"
)

// deleteSessionWrite deletes a session via the local store or worker.
func (m Model) deleteSessionWrite(id, label string) workerWrite {
	st, d := m.Store, m.Daemon
	return workerWrite{label: label, run: func() error {
		if st != nil {
			return st.DeleteSession(id)
		}
		if d != nil {
			return d.DeleteSession(id)
		}
		return fmt.Errorf("no store or worker available")
	}}
}

// renameSessionWrites renames a session through the worker, which also marks
// it as renamed by the user, or through the local store.
func (m Model) renameSessionWrites(id, title string) []workerWrite {
	if d := m.Daemon; d != nil {
		return []workerWrite{{label: "rename via worker", run: func() error { return d.RenameSession(id, title) }}}
	}
	if st := m.Store; st != nil {
		return []workerWrite{{label: "update session title", run: func() error { return st.UpdateSessionTitle(id, title) }}}
	}
	return nil
}

// handleHistoryLoaded applies the messages loadSessionHistory fetched.
func (m Model) handleHistoryLoaded(msgs []domain.TranscriptMessage) Model {
	m.messages = msgs
	m.titled = len(msgs) > 0
	// Populate input history from past user messages (skip tool result messages).
	for _, msg := range msgs {
		if msg.Role == "user" && !msg.HasBlocks() {
			m.history = append(m.history, msg.Content)
		}
	}
	m.resuming = false
	return m
}

func (m Model) handleAskUser(msg AskUserMsg) (tea.Model, tea.Cmd) {
	m.pendingAsk = true
	m.pendingAskID = msg.AskID
	m.askPrompt = msg.Prompt
	m.permChoice = 0
	m.showShortcuts = false
	m.turnActive = false
	m.toolStatus = ""
	m.appendRuntimeLog("ask_user: " + summarizeForLog(msg.Prompt))
	return m, nil
}

func (m Model) handleToolStatus(msg ToolStatusMsg) (tea.Model, tea.Cmd) {
	if msg.Name == titleToolName {
		return m, nil
	}
	m.turnToolCount++
	m.startTool(msg.Name, msg.Input)
	m.turnCurrentTool = describeToolStart(msg.Name, msg.Input)
	m.toolStartTime = time.Now()
	m.toolStatus = "Running " + msg.Name + "..."
	m.appendRuntimeLog("tool_start: " + msg.Name)
	m.recentTools = append(m.recentTools, msg.Name)
	if len(m.recentTools) > 5 {
		m.recentTools = m.recentTools[len(m.recentTools)-5:]
	}
	// The turn's working tick redraws the elapsed time; no chain starts here.
	return m, nil
}

func (m Model) handleToolResult(msg ToolResultMsg) (tea.Model, tea.Cmd) {
	if msg.Name == titleToolName {
		return m.applyGeneratedTitle(msg), nil
	}
	m.toolStatus = fmt.Sprintf("Finished %s, waiting for model...", msg.Name)
	input := m.finishTool(msg.Name)
	m.turnCurrentTool = ""
	m.toolStartTime = time.Time{}
	// Set human-readable last action for status display.
	m.turnLastAction = describeToolAction(msg.Name, msg.Result)
	// Update todos cache from todo_write / todo_read results.
	if msg.Name == "todo_write" || msg.Name == "todo_read" {
		if items := parseTodosFromResult(msg.Result); len(items) > 0 {
			m.todosCache = items
		}
	}
	// Track file changes for status display.
	editedPath := ""
	if msg.Name == "file_edit" || msg.Name == "file_write" {
		if m.turnFilesChanged == nil {
			m.turnFilesChanged = make(map[string]string)
		}
		if m.filePathToBlockIdx == nil {
			m.filePathToBlockIdx = make(map[string]int)
		}
		// Extract filename from result (first word or path-like string).
		// Default to "M" (modified); precise A/M/D detection can be refined later.
		if parts := strings.Fields(msg.Result); len(parts) > 0 {
			for _, p := range parts {
				if strings.Contains(p, ".") && (strings.Contains(p, "/") || strings.Contains(p, "\\") || strings.Contains(p, ".go") || strings.Contains(p, ".ts") || strings.Contains(p, ".py")) {
					m.turnFilesChanged[p] = "M"
					editedPath = p
					break
				}
			}
		}
	}
	m.appendRuntimeLog(fmt.Sprintf("tool_done: %s error=%t bytes=%d", msg.Name, msg.IsError, len(msg.Result)))
	var extraCmd tea.Cmd
	if msg.Name == "bash_background" && !msg.IsError {
		id, cmd := parseBgJobStarted(msg.Result)
		var watchCmd tea.Cmd
		m, watchCmd = m.watchBackgroundJobs(id, cmd)
		extraCmd = watchCmd
	}
	result := msg.Result
	if m.Prefs.HideDiffs {
		if idx := strings.Index(result, diff.DiffSentinel); idx != -1 {
			result = result[:idx]
		}
	}
	m = m.addToolCall(toolCall{name: msg.Name, input: input, result: result, isError: msg.IsError})
	if editedPath != "" {
		// The right pane scrolls here when the file is clicked.
		m.filePathToBlockIdx[editedPath] = m.groupBlock - 1
	}
	return m, extraCmd
}

func (m Model) handleTurnDone(msg TurnDoneMsg) (tea.Model, tea.Cmd) {
	m.turnActive = false
	m.runningTools = nil
	m.toolStatus = ""
	m.turnToolCount = 0
	// turnFilesChanged is intentionally NOT cleared here so the activity pane
	// keeps showing what changed after the agent stops. The next submit clears it.
	m.turnCurrentTool = ""
	m.toolStartTime = time.Time{}
	m.streaming = false
	// streamBuf is already flushed to viewport by handleStreamDone
	m.streamBuf = ""
	m.streamFlushedLen = 0
	m.appendRuntimeLog("turn_done: " + msg.StopReason)

	// Auto-submit next queued message if any.
	if len(m.pendingQueue) > 0 {
		next := m.pendingQueue[0]
		m.pendingQueue = m.pendingQueue[1:]
		m.appendRuntimeLog(fmt.Sprintf("queue: auto-submitting (%d remaining)", len(m.pendingQueue)))
		return m.submit(next)
	}

	return m.requestSuggestion()
}

func (m Model) handleUndoDone(msg UndoDoneMsg) (tea.Model, tea.Cmd) {
	if msg.Err != nil {
		return m, PrintToScrollback(m.renderError("Undo failed: " + msg.Err.Error()))
	}
	text := fmt.Sprintf("Undid agent turn %d.", msg.RestoredTurn)
	return m, PrintToScrollback(WelcomeStyle.Render(text))
}

func (m Model) handleRedoDone(msg RedoDoneMsg) (tea.Model, tea.Cmd) {
	if msg.Err != nil {
		return m, PrintToScrollback(m.renderError("Redo failed: " + msg.Err.Error()))
	}
	text := fmt.Sprintf("Redid agent turn %d.", msg.RestoredTurn)
	return m, PrintToScrollback(WelcomeStyle.Render(text))
}

// handleShellResult processes the result of a shell command.
func (m Model) handleShellResult(msg ShellResultMsg) (tea.Model, tea.Cmd) {
	m.shellLastOK = msg.Err == nil
	return m, PrintToScrollback(msg.Output)
}

func (m Model) handlePaste(msg PasteMsg) (tea.Model, tea.Cmd) {
	if msg.Err != nil || m.turnActive {
		return m, nil
	}
	pasted := strings.ReplaceAll(msg.Text, "\r\n", "\n")
	pasted = strings.ReplaceAll(pasted, "\r", "\n")
	pasted = strings.TrimRight(sanitizeText(pasted), "\n")
	pasted, notice := m.fitInput(pasted)
	if pasted != "" {
		m.insertInputAtCursor(pasted)
		m.resetHistory()
	}
	return m, notice
}

func (m Model) handleClipboardWrite(msg ClipboardWriteMsg) (tea.Model, tea.Cmd) {
	var sysText string
	if msg.Err != nil {
		sysText = "Copy failed: " + msg.Err.Error()
	} else if msg.OK {
		sysText = "Copied to clipboard."
	}
	if sysText != "" {
		sys := domain.TranscriptMessage{Role: "system", Content: sysText}
		m.messages = append(m.messages, sys)
		return m, PrintToScrollback(FormatMessageForScrollback(sys, m.chatWidth()))
	}
	return m, nil
}

func (m Model) handleBranchDone(msg BranchDoneMsg) (tea.Model, tea.Cmd) {
	if msg.Err != nil {
		return m, PrintToScrollback(m.renderError("Branch failed: " + msg.Err.Error()))
	}
	m.Session = msg.Session
	m.messages = nil
	m.inputTokens = msg.Session.InputTokens
	m.outputTokens = msg.Session.OutputTokens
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
	return m, tea.Batch(
		PrintToScrollback(WelcomeStyle.Render(fmt.Sprintf("Branched to new session %s", msg.Session.ID[:8]))),
		m.loadSessionHistory(),
	)
}

func (m *Model) resetNewSession() {
	m.messages = nil
	m.inputTokens = 0
	m.outputTokens = 0
	m.lastInputTokens = 0
	m.lastOutputTokens = 0
	m.cacheCreationInputTokens = 0
	m.cacheReadInputTokens = 0
	m.lastCacheCreationInputTokens = 0
	m.lastCacheReadInputTokens = 0
	m.titled = false
	m.history = nil
	m.historyIdx = -1
	m.historyDraft = ""
	m.clearTranscript()
}

// clearTranscript empties the transcript and forgets the indexes that
// pointed into it: the newest tool group (Ctrl+O), a live pipeline and the
// files the activity panel scrolls to.
func (m *Model) clearTranscript() {
	m.chatViewport.Clear()
	m.groupBlock, m.curGroup = 0, toolGroup{}
	m.pipelineActive, m.pipelineResults, m.pipelineDeps = false, nil, nil
	m.filePathToBlockIdx = map[string]int{}
}

func (m Model) handleQRCommand(args []string) (tea.Model, tea.Cmd) {
	if m.Daemon == nil {
		return m, PrintToScrollback(m.renderError("No worker connection available."))
	}

	if len(args) > 1 || (len(args) == 1 && args[0] != "new") {
		return m, PrintToScrollback(m.renderError("Usage: /qr [new]"))
	}
	if m.hubBaseURL != "" {
		return m, PrintToScrollback(m.renderError("Mobile QR pairing works only on a direct worker connection, not through a Hub."))
	}
	d, rotate := m.Daemon, len(args) == 1
	m.pendingWork = "Fetching the connection QR code…"
	return m, func() tea.Msg {
		qr, err := d.ConnectionQRCode(rotate)
		return qrCodeMsg{qr: qr, err: err}
	}
}

// qrCodeMsg carries the worker's connection QR code for /qr.
type qrCodeMsg struct {
	qr  string
	err error
}

func (m Model) handleQRCode(msg qrCodeMsg) (tea.Model, tea.Cmd) {
	m.pendingWork = ""
	if msg.err != nil {
		return m, PrintToScrollback(m.renderError(msg.err.Error()))
	}
	return m, PrintToScrollback(strings.Join([]string{
		FooterHead.Render("Mobile Connection QR Code"),
		"",
		msg.qr,
		"",
		FooterMeta.Render("Scan this QR code with the muxd mobile app to connect."),
		FooterMeta.Render("Keep the QR code private. It contains the worker's authentication token."),
	}, "\n"))
}

// sessionRefreshedMsg carries the messages /refresh fetched.
type sessionRefreshedMsg struct {
	sessionID    string
	msgs         []domain.TranscriptMessage
	agentRunning bool
	err          error
}

func (m Model) refreshCurrentSession() (tea.Model, tea.Cmd) {
	if m.Daemon == nil && m.Store == nil {
		return m, PrintToScrollback(m.renderError("No session store available."))
	}
	d, st, sessionID := m.Daemon, m.Store, m.currentSessionID()
	m.pendingWork = "Refreshing the session…"
	return m, func() tea.Msg {
		msg := sessionRefreshedMsg{sessionID: sessionID}
		if d != nil {
			msg.msgs, msg.err = d.GetMessages(sessionID)
			if msg.err == nil {
				msg.agentRunning = d.IsAgentRunning(sessionID)
			}
		} else {
			msg.msgs, msg.err = st.GetMessages(sessionID)
		}
		return msg
	}
}

// handleSessionRefreshed prints the messages that arrived since the last
// load, unless the user switched sessions while /refresh was in flight.
func (m Model) handleSessionRefreshed(msg sessionRefreshedMsg) (tea.Model, tea.Cmd) {
	m.pendingWork = ""
	if msg.sessionID != m.currentSessionID() {
		return m, nil
	}
	if msg.err != nil {
		return m, PrintToScrollback(m.renderError("Refresh failed: " + msg.err.Error()))
	}
	msgs := msg.msgs
	oldLen := len(m.messages)
	if oldLen > len(msgs) {
		oldLen = 0
	}

	var newLines []string
	for _, msg := range msgs[oldLen:] {
		if msg.Role == "system" {
			continue
		}
		newLines = append(newLines, FormatBlockMessage(msg, m.chatWidth()))
		if msg.Role == "user" && !msg.HasBlocks() {
			m.history = append(m.history, msg.Content)
		}
	}

	m.messages = msgs
	m.appendRuntimeLog(fmt.Sprintf("refresh: loaded=%d new=%d", len(msgs), len(msgs)-oldLen))

	// Restore activity state when the agent is still running.
	if msg.agentRunning {
		m.turnActive = true
		m.turnStartTime = time.Now()
		m.toolStatus = "Agent is working..."
	}

	if len(newLines) == 0 {
		if m.turnActive {
			return m, PrintToScrollback(WelcomeStyle.Render("No new messages. Agent is running..."))
		}
		return m, PrintToScrollback(WelcomeStyle.Render("No new messages."))
	}
	return m, PrintToScrollback(strings.Join(newLines, "\n\n"))
}

// currentSessionID returns the open session's ID, or "" when none is open.
// Results of worker requests carry the ID they were made for, so a result
// that arrives after the user switched sessions can be dropped.
func (m Model) currentSessionID() string {
	if m.Session == nil {
		return ""
	}
	return m.Session.ID
}

// workerWrite is one change sent to the worker or store. A failure is
// reported in the transcript.
type workerWrite struct {
	label string
	run   func() error
}

// workerWritesCmd runs writes in order off the Update loop. Stderr is not
// an option: it would draw over the full-screen view.
func workerWritesCmd(writes ...workerWrite) tea.Cmd {
	if len(writes) == 0 {
		return nil
	}
	return func() tea.Msg {
		var failed []string
		for _, w := range writes {
			if err := w.run(); err != nil {
				failed = append(failed, ErrorLineStyle.Render(sanitizeText("✗ "+w.label+": "+err.Error())))
			}
		}
		if len(failed) == 0 {
			return nil
		}
		return AppendViewMsg{Text: strings.Join(failed, "\n")}
	}
}

// titleToolName is the agent's internal title step. It reports through tool
// events but is not a tool the user asked for, so it never reaches the
// conversation or the activity panel.
const titleToolName = "generate_title"

// applyGeneratedTitle stores the generated session title. The agent reports it
// as "<title> (model: <id>)".
func (m Model) applyGeneratedTitle(msg ToolResultMsg) Model {
	if msg.IsError || m.Session == nil {
		return m
	}
	title, _, _ := strings.Cut(msg.Result, " (model: ")
	if title = strings.TrimSpace(title); title != "" {
		m.Session.Title = title
	}
	return m
}
