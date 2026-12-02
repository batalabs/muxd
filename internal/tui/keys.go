// Copyright (c) 2026 muxd.sh by Bata Labs
// SPDX-License-Identifier: MIT

package tui

import (
	"strings"
	"time"

	tea "github.com/charmbracelet/bubbletea"
)

// handleKey dispatches a key by mode: pickers and overlays first, then shell
// mode, copy mode and global hotkeys, the command bar, and the main input.
func (m Model) handleKey(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	// Any key ends a shown selection; Esc only does that.
	if m.sel.shown || m.sel.note != "" {
		m.sel = textSelection{}
		if msg.Type == tea.KeyEsc {
			return m, nil
		}
	}
	if next, cmd, ok := m.routeOverlayKey(msg); ok {
		return next, cmd
	}
	if m.shellActive {
		return m.handleShellKey(msg)
	}
	if next, cmd, ok := m.routeGlobalKey(msg); ok {
		return next, cmd
	}
	// If Enter is pending (debounce) and another key arrived, this is a
	// paste — buffer the pending Enter as a literal newline.
	if m.enterPending && msg.Type != tea.KeyEnter {
		m.enterPending = false
		m.inputBuf = append(m.inputBuf, '\n')
	}
	if next, ok := m.routeCommandBarKey(msg); ok {
		return next, nil
	}
	return m.handleInputKey(msg)
}

// routeOverlayKey sends the key to the active picker or overlay, if any.
func (m Model) routeOverlayKey(msg tea.KeyMsg) (tea.Model, tea.Cmd, bool) {
	switch {
	case m.accountPicker != nil:
		return handled(m.handleAccountModelKey(msg))
	case m.nodePicker.IsActive():
		return handled(m.handleNodePickerKey(msg))
	case m.picker.IsActive():
		return handled(m.handlePickerKey(msg))
	case m.toolPicker.IsActive():
		return handled(m.handleToolPickerKey(msg))
	case m.configPicker.IsActive():
		return handled(m.handleConfigPickerKey(msg))
	case m.spinnerPicker.IsActive():
		return handled(m.handleSpinnerPickerKey(msg))
	case m.localFilePicker != nil:
		return handled(m.handleLocalFilePickerKey(msg))
	case m.localTransferPicker.IsActive():
		return handled(m.handleLocalTransferPickerKey(msg))
	case m.remoteFilePicker.IsActive():
		return handled(m.handleRemoteFilePickerKey(msg))
	case m.emojiPicker.IsActive():
		return handled(m.handleEmojiPickerKey(msg))
	}
	return m, nil, false
}

// routeGlobalKey handles copy mode and the hotkeys that work in any input mode.
func (m Model) routeGlobalKey(msg tea.KeyMsg) (tea.Model, tea.Cmd, bool) {
	if next, cmd, ok := m.routeCopyModeKey(msg); ok {
		return next, cmd, true
	}

	// Pane toggle hotkey. F2 toggles the right pane (activity).
	// F2 is used instead of Ctrl+2 because Ctrl+digit isn't sent distinguishably
	// by many terminals.
	if msg.Type == tea.KeyF2 {
		m = togglePane(m, "right")
		pw := computePaneWidths(m.width, m.rightPaneState)
		chatWidth := pw.chat
		if chatWidth < 1 {
			chatWidth = 1
		}
		m.chatViewport.SetSize(chatWidth, m.chatViewport.vp.Height)
		return m, savePaneStateCmd(m), true
	}

	// F4 opens the Hub dashboard in the browser. Equivalent to /dashboard.
	if msg.Type == tea.KeyF4 {
		next, cmd := m.openDashboard()
		return next, cmd, true
	}

	// F3 opens the worker picker (Hub mode only). Equivalent to /workers.
	if msg.Type == tea.KeyF3 && m.hubBaseURL != "" {
		return m, m.openNodePicker(), true
	}
	return m, nil, false
}

// routeCopyModeKey toggles copy mode and handles its scrolling keys.
func (m Model) routeCopyModeKey(msg tea.KeyMsg) (tea.Model, tea.Cmd, bool) {
	// Ctrl+S toggles copy mode, which turns mouse tracking off so the
	// terminal selects text itself and converts the wheel to arrow keys.
	if msg.Type == tea.KeyCtrlS {
		m.copyMode = !m.copyMode
		if m.copyMode {
			m.chatViewport.userScrolled = true // prevent auto-snap to bottom
			return m, tea.DisableMouse, true
		}
		return m, tea.EnableMouseCellMotion, true
	}
	// In copy mode: Escape exits, arrow keys scroll viewport.
	if m.copyMode {
		switch msg.Type {
		case tea.KeyEscape:
			m.copyMode = false
			return m, tea.EnableMouseCellMotion, true
		case tea.KeyUp:
			m.chatViewport.vp.ScrollUp(3)
			return m, nil, true
		case tea.KeyDown:
			m.chatViewport.vp.ScrollDown(3)
			return m, nil, true
		case tea.KeyPgUp:
			m.chatViewport.vp.HalfPageUp()
			return m, nil, true
		case tea.KeyPgDown:
			m.chatViewport.vp.HalfPageDown()
			return m, nil, true
		}
	}
	return m, nil, false
}

// routeCommandBarKey handles the keys the command bar owns while it is open.
// Other keys fall through to the main input.
func (m Model) routeCommandBarKey(msg tea.KeyMsg) (Model, bool) {
	if !m.commandBarActive {
		return m, false
	}
	switch msg.Type {
	case tea.KeyEsc:
		m.flushInputBuf()
		m = closeCommandBar(m)
	case tea.KeyTab:
		if keyIsTab(msg) {
			m = m.commandBarComplete()
		}
	case tea.KeyUp:
		if len(m.commandBarHistory) > 0 {
			if m.commandBarHistoryIdx < len(m.commandBarHistory)-1 {
				m.commandBarHistoryIdx++
			}
			m.commandBarInput = m.commandBarHistory[len(m.commandBarHistory)-1-m.commandBarHistoryIdx]
		}
	case tea.KeyDown:
		if m.commandBarHistoryIdx > 0 {
			m.commandBarHistoryIdx--
			m.commandBarInput = m.commandBarHistory[len(m.commandBarHistory)-1-m.commandBarHistoryIdx]
		} else {
			m.commandBarHistoryIdx = -1
			m.commandBarInput = ""
		}
	case tea.KeyBackspace:
		if len(m.commandBarInput) > 0 {
			m.commandBarInput = m.commandBarInput[:len(m.commandBarInput)-1]
			m.commandBarCompletionIdx = 0
		}
	case tea.KeyRunes:
		m.commandBarInput += filterNulls(msg.Runes)
		m.commandBarCompletionIdx = 0
	default:
		return m, false
	}
	return m, true
}

// handleEnterConfirmed runs the real Enter action (submit, ask response, etc.)
// after the debounce timer confirms this was not a paste.
func (m Model) handleEnterConfirmed() (tea.Model, tea.Cmd) {
	if m.commandBarActive {
		var cmd string
		m, cmd = commandBarSubmit(m)
		return m.handleSlashCommand(cmd)
	}
	if m.turnActive {
		return m.queueDraft()
	}
	if m.pendingAsk {
		answer := strings.TrimSpace(m.input)
		if answer == "" {
			return m, nil
		}
		return m.sendAskAnswer(answer, m.questionEcho(answer))
	}
	m.acceptLiveSlash()
	if m.completionOn {
		if m.completionAt && len(m.completions) > 0 {
			m.replaceAtReference(m.completions[m.completionIdx])
			m.dismissCompletions()
			return m, nil
		}
		selected := m.input
		m.dismissCompletions()
		if CommandExpectsArgs(selected) {
			m.setInput(selected + " ")
			return m, nil
		}
		m.setInput(selected)
	}
	trimmed := strings.TrimSpace(m.input)
	if trimmed == "" {
		m.setInput("")
		return m, nil
	}
	return m.submit(trimmed)
}

// queueDraft queues the draft while a turn runs; it is sent when the turn
// ends. Slash commands stay in the prompt until then.
func (m Model) queueDraft() (tea.Model, tea.Cmd) {
	trimmed := strings.TrimSpace(m.input)
	if strings.HasPrefix(trimmed, "/") {
		return m, nil
	}
	if trimmed == "" {
		m.setInput("")
		return m, nil
	}
	return m.submitToAgent(trimmed)
}

// quitConfirmWindow is how long a first Ctrl+C on an empty prompt waits for a second.
const quitConfirmWindow = 2 * time.Second

// cancelAgentCmd asks the worker to stop the running agent loop and reports
// a failure in the scrollback.
func (m Model) cancelAgentCmd() tea.Cmd {
	if m.Daemon == nil || m.Session == nil {
		return nil
	}
	d, sessionID := m.Daemon, m.Session.ID
	return func() tea.Msg {
		if err := d.Cancel(sessionID); err != nil {
			return AppendViewMsg{Text: m.renderError("Cancel failed: " + err.Error())}
		}
		return nil
	}
}
