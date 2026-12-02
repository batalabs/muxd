// Copyright (c) 2026 muxd.sh by Bata Labs
// SPDX-License-Identifier: MIT

package tui

import (
	"fmt"
	"os"
	"strings"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/batalabs/muxd/internal/tools"
)

// sessionCommands need an active session. In Hub mode the TUI has a client
// but no session until a worker is picked.
var sessionCommands = map[string]bool{
	"/branch":  true,
	"/rename":  true,
	"/refresh": true,
	"/consult": true,
}

// noSessionText explains how to get a session in the current connection mode.
func (m Model) noSessionText() string {
	if m.hubBaseURL != "" {
		return "No session. Pick a worker first with F3 or /workers."
	}
	return "No session active. Use /new to create one."
}

// handleSlashCommand dispatches a /command. Unknown commands are submitted
// to the agent as a regular message.
func (m Model) handleSlashCommand(input string) (tea.Model, tea.Cmd) {
	m.setInput("")

	clean := strings.Map(func(r rune) rune {
		if r < 32 && r != '\n' && r != '\t' {
			return -1
		}
		return r
	}, strings.TrimSpace(input))

	parts := strings.Fields(clean)
	if len(parts) == 0 {
		return m, nil
	}
	cmd := strings.ToLower(parts[0])

	if m.Session == nil && sessionCommands[cmd] {
		return m, PrintToScrollback(m.renderError(m.noSessionText()))
	}

	switch cmd {
	case "/clear":
		m.messages = nil
		m.inputTokens = 0
		m.outputTokens = 0
		m.lastInputTokens = 0
		m.lastOutputTokens = 0
		m.cacheCreationInputTokens = 0
		m.cacheReadInputTokens = 0
		m.lastCacheCreationInputTokens = 0
		m.lastCacheReadInputTokens = 0
		m.clearTranscript()
		return m, nil

	case "/exit", "/quit":
		return m, tea.Quit

	case "/new":
		return m.handleNewCommand()

	case "/refresh":
		return m.refreshCurrentSession()

	case "/workers", "/nodes":
		if m.hubBaseURL == "" {
			return m, PrintToScrollback(m.renderError("Workers are only available on a shared Hub. Connect to one with muxd setup <hub-url>."))
		}
		return m, m.openNodePicker()

	case "/model":
		if m.hubAccount && m.accountWorker != nil {
			return m.selectAccountWorker(m.accountWorker)
		}
		if m.hubBaseURL == "" && m.Daemon != nil {
			return m.openSavedModels()
		}
		return m, PrintToScrollback(m.renderError("Choose a Hub worker first, or use /config to change the model."))

	case "/branch":
		return m.handleBranchCommand(parts)

	case "/rename":
		if len(parts) < 2 {
			return m, PrintToScrollback(m.renderError("Usage: /rename <new title>"))
		}
		newTitle := strings.Join(parts[1:], " ")
		writes := m.renameSessionWrites(m.Session.ID, newTitle)
		m.Session.Title = newTitle
		m.titled = true
		return m, tea.Batch(
			workerWritesCmd(writes...),
			PrintToScrollback(WelcomeStyle.Render(fmt.Sprintf("Session renamed to: %s", newTitle))),
		)

	case "/sessions":
		return m, m.openSessionPicker()

	case "/continue", "/resume":
		return m.handleContinueCommand(parts)

	case "/config":
		return m.handleConfigCommand(parts)

	case "/undo", "/redo":
		if m.Daemon == nil || m.Session == nil {
			return m, PrintToScrollback(m.renderError("Connect to a worker session first."))
		}
		if m.turnActive {
			return m, PrintToScrollback(m.renderError("Wait for the current turn to finish."))
		}
		return m, restoreWorktreeCmd(m.Daemon, m.Session.ID, cmd == "/redo")

	case "/sh":
		m.shellActive = true
		m.shellInput = ""
		m.shellInputCursor = 0
		m.shellLastOK = true
		// Get current working directory for shell prompt
		cwd, err := os.Getwd()
		if err != nil {
			cwd = "~"
		}
		m.shellCwd = cwd
		return m, PrintToScrollback(WelcomeStyle.Render("Entered muxd shell. Type commands directly. Use 'exit' to return."))

	case "/attach":
		return m.handleAttachCommand(clean)

	case "/remote-files":
		if m.Daemon == nil {
			return m, PrintToScrollback(m.renderError("No worker connection available."))
		}
		m.remoteFilePicker = NewRemoteFilePicker()
		m.remoteCopyAttach = true
		m.remoteFilePicker.loading = true
		m.remoteFilePicker.loadingLabel = "Loading"
		m.remoteFilePicker.loadingFrame = 0
		return m, tea.Batch(pickerProgressTickCmd(), loadRemoteFilesCmd(m.Daemon, m.remoteFilePicker.path))

	case "/transfer":
		return m.handleTransferCommand(parts)

	case "/qr":
		return m.handleQRCommand(parts[1:])

	case "/dashboard":
		return m.openDashboard()
	case "/emoji":
		m.emojiPicker = NewEmojiPicker(m.Prefs.FooterEmoji)
		return m, nil

	case "/spinner":
		m.spinnerPicker = NewSpinnerPicker(m.Prefs.Get("theme.spinner"))
		return m, nil

	case "/remember":
		return m.handleRememberCommand(parts[1:])

	case "/prompt":
		_, args := cutCommandWord(clean)
		return m.handlePromptCommand(args)

	case "/skills":
		return m.handleSkillCommand("")

	case "/skill":
		_, args := cutCommandWord(clean)
		return m.handleSkillCommand(args)

	case "/tools":
		return m.handleToolsCommand(parts[1:])

	case "/lsp":
		return m, PrintToScrollback(WelcomeStyle.Render(tools.LSPStatus()))

	case "/schedule":
		return m.handleScheduleCommand(parts[1:])

	case "/consult":
		return m.handleConsultCommand(clean)

	case "/help":
		_, topic := cutCommandWord(clean)
		return m.handleHelpCommand(topic)

	case "/permissions", "/permission":
		return m.handlePermissionsCommand(parts)

	case "/thinking":
		return m.handleThinkingCommand(parts)

	case "/mode":
		return m.handleModeCommand(parts)

	default:
		// Not a known command — submit as a regular message to the agent.
		return m.submitToAgent(input)
	}
}
