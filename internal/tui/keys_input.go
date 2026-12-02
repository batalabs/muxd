// Copyright (c) 2026 muxd.sh by Bata Labs
// SPDX-License-Identifier: MIT

package tui

import (
	"fmt"
	"strings"
	"time"

	tea "github.com/charmbracelet/bubbletea"
)

// handleInputKey handles a key typed into the main chat input.
func (m Model) handleInputKey(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	if req, ok := m.permission(); ok {
		return m.handlePermissionKey(req, msg)
	}
	if m.mcpTrust != nil {
		return m.handleMCPTrustKey(msg)
	}
	if next, ok := m.handleBottomKey(msg); ok {
		return next, nil
	}
	m, consumed := m.handleSuggestionKey(msg)
	if consumed {
		return m, nil
	}
	if m.showShortcuts {
		// Any key closes the shortcuts panel; Esc and "?" only close it.
		m.showShortcuts = false
		if msg.Type == tea.KeyEsc || (msg.Type == tea.KeyRunes && string(msg.Runes) == "?") {
			return m, nil
		}
	}
	switch msg.Type {
	case tea.KeyCtrlC:
		return m.handleCtrlC()
	case tea.KeyCtrlD:
		if m.input == "" && !m.turnActive {
			return m, tea.Quit
		}
		return m, nil
	case tea.KeyEsc:
		return m.handleEscKey()
	case tea.KeyShiftTab:
		// Shift+Tab steps back through an open completion list; otherwise
		// it switches the permission mode.
		if !(m.completionOn && len(m.completions) > 0) && keyIsShiftTab(msg) {
			return m.cyclePermissionMode()
		}
		return m.handleCompletionKey(msg), nil
	case tea.KeyTab, tea.KeyUp, tea.KeyDown:
		return m.handleCompletionKey(msg), nil
	case tea.KeyEnter:
		return m.handleEnterKey(msg)
	case tea.KeyCtrlO:
		next, _ := m.toggleToolDetails()
		return next, nil
	case tea.KeyCtrlV, tea.KeyInsert, tea.KeyCtrlY, tea.KeyCtrlK, tea.KeyCtrlR:
		return m.handleShortcutKey(msg)
	case tea.KeySpace:
		m.dismissCompletions()
		m.lastKeypressTime = time.Now()
		return m, m.bufferInput(" ")
	case tea.KeyRunes:
		return m.handleRuneKey(msg)
	default:
		return m.handleEditKey(msg), nil
	}
}

// interruptTurn cancels a pending ask or a running turn. It reports false
// when there is nothing to interrupt.
func (m Model) interruptTurn() (Model, tea.Cmd, bool) {
	if m.pendingAsk {
		m.pendingAsk = false
		m.pendingAskID = ""
		m.askPrompt = ""
		m.toolStatus = ""
		return m, tea.Batch(m.cancelAgentCmd(), PrintToScrollback(WelcomeStyle.Render("Agent loop canceled."))), true
	}
	if m.turnActive {
		m.turnActive = false
		m.runningTools = nil
		m.turnCurrentTool = ""
		m.streaming = false
		m.toolStatus = ""
		queueMsg := ""
		if len(m.pendingQueue) > 0 {
			queueMsg = fmt.Sprintf(" (%d queued messages discarded)", len(m.pendingQueue))
		}
		m.pendingQueue = nil
		return m, tea.Batch(m.cancelAgentCmd(), PrintToScrollback(WelcomeStyle.Render("Agent loop canceled."+queueMsg))), true
	}
	return m, nil, false
}

func (m Model) handleCtrlC() (tea.Model, tea.Cmd) {
	m.flushInputBuf()
	if m.completionOn {
		m.dismissCompletions()
		return m, nil
	}
	if next, cmd, ok := m.interruptTurn(); ok {
		return next, cmd
	}
	// When idle, Ctrl+C first clears what was typed; on an empty prompt a
	// second press within two seconds quits, so one stray press is safe.
	if m.input != "" {
		m.setInput("")
		return m, nil
	}
	if time.Since(m.quitArmedAt) < quitConfirmWindow {
		return m, tea.Quit
	}
	m.quitArmedAt = time.Now()
	// The hint row shows the confirmation; a tick redraws it once it expires.
	return m, tea.Tick(quitConfirmWindow, func(time.Time) tea.Msg { return quitDisarmMsg{} })
}

func (m Model) handleEscKey() (tea.Model, tea.Cmd) {
	m.flushInputBuf()
	if m.completionOn {
		m.dismissCompletions()
		return m, nil
	}
	if next, cmd, ok := m.interruptTurn(); ok {
		return next, cmd
	}
	if m.input != "" {
		m.setInput("")
	}
	return m, nil
}

// handleCompletionKey handles Tab, Shift+Tab and the arrows, which move
// through completions and otherwise browse input history.
func (m Model) handleCompletionKey(msg tea.KeyMsg) Model {
	switch {
	case msg.Type == tea.KeyTab && keyIsTab(msg):
		m.flushInputBuf()
		if !m.turnActive {
			m.handleCompletionTab()
		}
	case msg.Type == tea.KeyShiftTab && keyIsShiftTab(msg):
		m.flushInputBuf()
		if !m.turnActive {
			m.handleCompletionShiftTab()
		}
	case msg.Type == tea.KeyUp && keyIsUp(msg):
		m.flushInputBuf()
		if m.moveSlashSelection(-1) {
			return m
		}
		if !m.turnActive && !m.handleCompletionUp() {
			m.dismissCompletions()
			m.browseHistoryBack()
		}
	case msg.Type == tea.KeyDown && keyIsDown(msg):
		m.flushInputBuf()
		if m.moveSlashSelection(1) {
			return m
		}
		if !m.turnActive && !m.handleCompletionDown() {
			m.dismissCompletions()
			m.browseHistoryForward()
		}
	}
	return m
}

func (m Model) handleEnterKey(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	// Bracketed paste flag (Unix): insert literal newline immediately.
	if msg.Paste {
		m.flushInputBuf()
		m.insertInputAtCursor("\n")
		return m, nil
	}
	// On Windows the Paste flag is never set. Debounce Enter: wait
	// briefly and if more keystrokes arrive it was a paste.
	m.enterPending = true
	m.enterSeq++
	seq := m.enterSeq
	m.lastKeypressTime = time.Now()
	return m, tea.Tick(50*time.Millisecond, func(time.Time) tea.Msg {
		return enterDebounceMsg{seq: seq}
	})
}

// handleShortcutKey handles the clipboard and session picker shortcuts.
func (m Model) handleShortcutKey(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	switch msg.Type {
	case tea.KeyCtrlV:
		m.flushInputBuf()
		m.dismissCompletions()
		return m, ReadClipboardCmd()
	case tea.KeyInsert:
		m.flushInputBuf()
		if m.turnActive {
			return m, nil
		}
		m.dismissCompletions()
		return m, ReadClipboardCmd()
	case tea.KeyCtrlY:
		return m, WriteClipboardCmd(m.lastAssistantMessage())
	case tea.KeyCtrlK:
		return m, WriteClipboardCmd(m.plainTranscript())
	case tea.KeyCtrlR:
		m.flushInputBuf()
		if !m.turnActive {
			return m, m.openSessionPicker()
		}
	}
	return m, nil
}

// handleEditKey handles cursor movement and deletion in the main input.
// Any other key only dismisses completions.
func (m Model) handleEditKey(msg tea.KeyMsg) Model {
	switch msg.Type {
	case tea.KeyCtrlJ:
		if !m.turnActive {
			m.dismissCompletions()
			m.flushInputBuf()
			m.insertInputAtCursor("\n")
			m.resetHistory()
		}
	case tea.KeyLeft:
		m.flushInputBuf()
		m.moveInputCursor(-1)
	case tea.KeyRight:
		m.flushInputBuf()
		m.moveInputCursor(1)
	case tea.KeyHome, tea.KeyCtrlA:
		m.flushInputBuf()
		m.moveInputCursorToStart()
	case tea.KeyEnd, tea.KeyCtrlE:
		m.flushInputBuf()
		m.moveInputCursorToEnd()
	case tea.KeyBackspace:
		m.flushInputBuf()
		m.dismissCompletions()
		if m.deleteInputBeforeCursor() {
			m.resetHistory()
		}
	case tea.KeyDelete:
		m.flushInputBuf()
		m.dismissCompletions()
		if m.deleteInputAtCursor() {
			m.resetHistory()
		}
	default:
		m.dismissCompletions()
	}
	return m
}

// handleRuneKey handles typed and pasted characters.
func (m Model) handleRuneKey(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	burst := len(m.inputBuf) > 0
	// Open the command bar when ':' is typed on an empty chat input.
	if m.input == "" && len(msg.Runes) == 1 && msg.Runes[0] == ':' {
		m = openCommandBar(m)
		return m, nil
	}
	// "?" on an empty prompt opens the shortcuts panel.
	if m.input == "" && len(m.inputBuf) == 0 && !m.pendingAsk && string(msg.Runes) == "?" {
		m.showShortcuts = true
		return m, nil
	}
	m.dismissCompletions()
	if msg.Paste && len(msg.Runes) > 0 {
		// Unix bracketed paste: entire paste in one message.
		m.flushInputBuf()
		pasted, notice := m.fitInput(sanitizeText(string(msg.Runes)))
		m.insertInputAtCursor(pasted)
		m.resetHistory()
		m.lastKeypressTime = time.Now()
		return m, notice
	}
	if len(msg.Runes) > 0 {
		m.lastKeypressTime = time.Now()
		// On Windows a paste arrives as keystrokes, so the cap applies here too.
		typed, notice := m.fitInput(filterNulls(msg.Runes))
		if typed == "" {
			return m, notice
		}
		// A key that joins a burst already waiting for the flush changes
		// nothing on screen: the first key of the burst did that.
		m.quietKey = burst && notice == nil
		return m, tea.Batch(m.bufferInput(typed), notice)
	}
	return m, nil
}

// moveSlashSelection moves the highlight in the slash command list with the
// arrow keys, opening the list from the live suggestions when needed. It
// reports false when no slash list is showing.
func (m *Model) moveSlashSelection(delta int) bool {
	if m.completionAt || !strings.HasPrefix(m.input, "/") {
		return false
	}
	if !m.completionOn {
		items := m.liveSlashSuggestions()
		if len(items) == 0 {
			return false
		}
		m.completions = items
		m.completionOn = true
		// The live list already highlights the first match, so the first
		// Down moves to the second one rather than doing nothing visible.
		m.completionIdx = min(1, len(items)-1)
		if delta < 0 {
			m.completionIdx = len(items) - 1
		}
		m.setInput(items[m.completionIdx])
		return true
	}
	if len(m.completions) == 0 {
		return false
	}
	m.completionIdx = (m.completionIdx + delta + len(m.completions)) % len(m.completions)
	m.setInput(m.completions[m.completionIdx])
	return true
}

// acceptLiveSlash turns the live slash suggestions into an open completion
// list so Enter runs the highlighted command instead of the partial name.
func (m *Model) acceptLiveSlash() {
	items := m.liveSlashSuggestions()
	if len(items) == 0 {
		return
	}
	for _, it := range items {
		if it == strings.TrimSpace(m.input) {
			return
		}
	}
	m.completions = items
	m.completionOn = true
	m.completionIdx = 0
	m.setInput(items[0])
}

// quitDisarmMsg fires when the Ctrl+C quit confirmation window ends, so the
// hint row redraws without the "press again" warning.
type quitDisarmMsg struct{}
