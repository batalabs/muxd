// Copyright (c) 2026 muxd.sh by Bata Labs
// SPDX-License-Identifier: MIT

package tui

import (
	"sort"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/batalabs/muxd/internal/config"
	"github.com/batalabs/muxd/internal/domain"
	"github.com/batalabs/muxd/internal/hub"
	"github.com/batalabs/muxd/internal/tools"
)

// handleNodePickerKey intercepts all keys when the node picker is active.
func (m Model) handleNodePickerKey(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	if keyIsUp(msg) {
		m.nodePicker.MoveUp()
		return m, nil
	}
	if keyIsDown(msg) {
		m.nodePicker.MoveDown()
		return m, nil
	}
	if keyIsTab(msg) {
		node := m.nodePicker.SelectedNode()
		if node != nil {
			return m.selectHubNode(node)
		}
		return m, nil
	}
	switch msg.Type {
	case tea.KeyEscape, tea.KeyCtrlC:
		m.nodePicker.Dismiss()
		// If no session exists (initial hub connect), quit
		if m.Session == nil {
			return m, tea.Quit
		}
		return m, nil

	case tea.KeyEnter:
		node := m.nodePicker.SelectedNode()
		if node == nil {
			return m, nil
		}
		return m.selectHubNode(node)

	case tea.KeyBackspace, tea.KeyDelete:
		m.nodePicker.BackspaceFilter()
		return m, nil

	default:
		if msg.Type == tea.KeyRunes && len(msg.Runes) > 0 {
			for _, r := range msg.Runes {
				m.nodePicker.AppendFilter(r)
			}
		}
		return m, nil
	}
}

func (m Model) selectHubNode(node *hub.Node) (tea.Model, tea.Cmd) {
	return m.selectAccountWorker(node)
}

func (m Model) selectAccountWorker(node *hub.Node) (tea.Model, tea.Cmd) {
	if m.streaming || m.turnActive {
		return m, PrintToScrollback(m.renderError("Wait for the active turn before switching workers."))
	}
	if node.Status != hub.StatusOnline || node.Workspace == "" {
		return m, PrintToScrollback(m.renderError("This worker is offline or has not reported a workspace."))
	}
	return m.openAccountModels(node)
}

// openNodePicker fetches nodes from the hub and opens the picker.
func (m Model) openNodePicker() tea.Cmd {
	baseURL := m.hubBaseURL
	token := m.hubToken
	return func() tea.Msg {
		nodes, err := hub.NewAccountHubClient(baseURL, token).ListNodes()
		return NodePickerMsg{Nodes: nodes, Err: err}
	}
}

// handlePickerKey intercepts all keys when the session picker is active.
func (m Model) handlePickerKey(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	switch m.picker.Mode() {
	case pickerRenaming:
		return m.handlePickerRename(msg)
	case pickerConfirmDelete:
		return m.handlePickerDelete(msg)
	default:
		return m.handlePickerBrowse(msg)
	}
}

func (m Model) handlePickerBrowse(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	if keyIsUp(msg) {
		m.picker.MoveUp()
		return m, nil
	}
	if keyIsDown(msg) {
		m.picker.MoveDown()
		return m, nil
	}
	switch msg.Type {
	case tea.KeyEsc, tea.KeyCtrlC:
		if m.picker.SelectedCount() > 0 {
			m.picker.ClearSelected()
			return m, nil
		}
		m.picker.Dismiss()
		m.picker = nil
		return m, nil

	case tea.KeyEnter:
		if m.picker.SelectedCount() >= 2 {
			return m, nil
		}
		sel := m.picker.SelectedSession()
		if sel == nil {
			return m, nil
		}
		sess := *sel
		m.picker.Dismiss()
		m.picker = nil
		// Switch to selected session
		m.Session = &sess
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

	case tea.KeyBackspace, tea.KeyDelete:
		m.picker.BackspaceFilter()
		return m, nil

	default:
		if msg.Type == tea.KeyRunes && len(msg.Runes) > 0 {
			// Space always toggles selection (never added to filter).
			if len(msg.Runes) == 1 && msg.Runes[0] == ' ' {
				m.picker.ToggleSelected()
				m.picker.MoveDown()
				return m, nil
			}
			for _, r := range msg.Runes {
				// 'r' starts rename, 'd' starts delete (only when filter is empty)
				if len(msg.Runes) == 1 && m.picker.filter == "" {
					switch msg.Runes[0] {
					case 'r':
						if m.picker.SelectedCount() <= 1 {
							m.picker.StartRename()
							return m, nil
						}
					case 'd':
						m.picker.StartDelete()
						return m, nil
					case 'a':
						m.picker.SelectAll()
						return m, nil
					}
				}
				m.picker.AppendFilter(r)
			}
		}
		return m, nil
	}
}

func (m Model) handlePickerRename(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	switch msg.Type {
	case tea.KeyEsc:
		m.picker.CancelMode()
		return m, nil
	case tea.KeyEnter:
		id, newTitle := m.picker.CommitRename()
		if id != "" && newTitle != "" {
			return m, workerWritesCmd(m.renameSessionWrites(id, newTitle)...)
		}
		return m, nil
	case tea.KeyBackspace, tea.KeyDelete:
		m.picker.BackspaceRename()
		return m, nil
	default:
		if msg.Type == tea.KeyRunes && len(msg.Runes) > 0 {
			for _, r := range msg.Runes {
				m.picker.AppendRename(r)
			}
		}
		return m, nil
	}
}

func (m Model) handlePickerDelete(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	switch msg.Type {
	case tea.KeyEsc:
		m.picker.CancelMode()
		return m, nil
	case tea.KeyRunes:
		if len(msg.Runes) == 1 {
			switch msg.Runes[0] {
			case 'y', 'Y':
				var writes []workerWrite
				if m.picker.SelectedCount() > 0 {
					for _, id := range m.picker.RemoveSelectedMulti() {
						writes = append(writes, m.deleteSessionWrite(id, "delete session "+id[:8]))
					}
				} else if id := m.picker.RemoveSelected(); id != "" {
					writes = append(writes, m.deleteSessionWrite(id, "delete session"))
				}
				return m, workerWritesCmd(writes...)
			case 'n', 'N':
				m.picker.CancelMode()
				return m, nil
			}
		}
	}
	return m, nil
}

// openSessionPicker fetches sessions and opens the picker.
func (m Model) openSessionPicker() tea.Cmd {
	daemon := m.Daemon
	store := m.Store
	return func() tea.Msg {
		var sessions []domain.Session
		var err error
		if daemon != nil {
			sessions, err = daemon.ListSessions("", 100)
		} else if store != nil {
			sessions, err = store.ListSessions("", 100)
		}
		return SessionPickerMsg{Sessions: sessions, Err: err}
	}
}

func (m Model) handleToolPickerKey(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	if keyIsUp(msg) {
		m.toolPicker.MoveUp()
		return m, nil
	}
	if keyIsDown(msg) {
		m.toolPicker.MoveDown()
		return m, nil
	}
	switch msg.Type {
	case tea.KeyEsc, tea.KeyCtrlC:
		m.toolPicker.Dismiss()
		m.toolPicker = nil
		return m, nil
	case tea.KeyEnter, tea.KeySpace:
		name := m.toolPicker.SelectedName()
		if name == "" {
			return m, nil
		}
		m.toolPicker.ToggleSelected()
		return m, nil
	case tea.KeyRunes:
		if len(msg.Runes) == 1 {
			switch msg.Runes[0] {
			case 'a', 'A':
				syncCmd := m.applyDisabledToolsSetting(m.toolPicker.DisabledMap())
				m.toolPicker.MarkApplied()
				return m, tea.Batch(syncCmd, PrintToScrollback(WelcomeStyle.Render("Applied tool changes.")))
			case 'c', 'C':
				m.toolPicker.ResetToBaseline()
				m.toolPicker.Dismiss()
				m.toolPicker = nil
				return m, PrintToScrollback(WelcomeStyle.Render("Canceled tool changes."))
			case 'p', 'P':
				// Cycle: safe -> coder -> research -> safe
				cur := m.toolPicker.DisabledMap()
				next := "safe"
				if mapsEqualBool(cur, tools.ToolProfileDisabledSet("safe")) {
					next = "coder"
				} else if mapsEqualBool(cur, tools.ToolProfileDisabledSet("coder")) {
					next = "research"
				}
				allNames := tools.ToolNames()
				if len(m.mcpToolNames) > 0 {
					allNames = append(allNames, m.mcpToolNames...)
					sort.Strings(allNames)
				}
				m.toolPicker = NewToolPicker(allNames, tools.ToolProfileDisabledSet(next))
				return m, PrintToScrollback(WelcomeStyle.Render("Staged tools profile: " + next + " (press 'a' to apply)"))
			}
		}
		if len(msg.Runes) > 0 {
			for _, r := range msg.Runes {
				if r >= 32 {
					m.toolPicker.AppendFilter(r)
				}
			}
		}
		return m, nil
	case tea.KeyBackspace, tea.KeyDelete:
		m.toolPicker.BackspaceFilter()
		return m, nil
	default:
		return m, nil
	}
}

func (m Model) handleEmojiPickerKey(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	if keyIsUp(msg) {
		m.emojiPicker.MoveUp()
		return m, nil
	}
	if keyIsDown(msg) {
		m.emojiPicker.MoveDown()
		return m, nil
	}
	switch msg.Type {
	case tea.KeyEsc, tea.KeyCtrlC:
		m.emojiPicker.Dismiss()
		m.emojiPicker = nil
		return m, nil
	case tea.KeyEnter:
		emoji := m.emojiPicker.Selected()
		name := m.emojiPicker.SelectedName()
		m.Prefs.FooterEmoji = emoji
		m.emojiPicker.Dismiss()
		m.emojiPicker = nil
		if err := config.SavePreferences(m.Prefs); err != nil {
			return m, PrintToScrollback(m.renderError("save config: " + err.Error()))
		}
		if name == "none" {
			return m, PrintToScrollback(WelcomeStyle.Render("Footer emoji removed."))
		}
		return m, PrintToScrollback(WelcomeStyle.Render("Footer emoji set to ") + footerEmojiGlyph(emoji) + WelcomeStyle.Render(" ("+name+")."))
	default:
		return m, nil
	}
}

func (m Model) handleSpinnerPickerKey(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	switch msg.Type {
	case tea.KeyEsc, tea.KeyCtrlC:
		m.spinnerPicker.Dismiss()
		m.spinnerPicker = nil
		return m, nil
	}
	if keyIsUp(msg) {
		m.spinnerPicker.MoveUp()
		return m, nil
	}
	if keyIsDown(msg) {
		m.spinnerPicker.MoveDown()
		return m, nil
	}
	if msg.Type == tea.KeyEnter {
		style := m.spinnerPicker.Selected()
		m.spinnerPicker.Dismiss()
		m.spinnerPicker = nil
		if err := m.Prefs.Set("theme.spinner", style); err != nil {
			return m, PrintToScrollback(m.renderError("Spinner update failed: " + err.Error()))
		}
		if err := config.SavePreferences(m.Prefs); err != nil {
			return m, PrintToScrollback(m.renderError("Config save failed: " + err.Error()))
		}
		syncCmd := m.applyConfigSetting("theme.spinner", style)
		return m, tea.Batch(syncCmd, PrintToScrollback(WelcomeStyle.Render("Spinner style set to "+style+".")))
	}
	return m, nil
}
