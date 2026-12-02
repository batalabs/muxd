// Copyright (c) 2026 muxd.sh by Bata Labs
// SPDX-License-Identifier: MIT

package tui

import (
	"github.com/charmbracelet/bubbles/spinner"
	tea "github.com/charmbracelet/bubbletea"
)

// Update handles Bubble Tea messages. Each route handles one family of
// messages and reports whether it recognized msg.
func (m Model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	routes := [...]func(Model, tea.Msg) (tea.Model, tea.Cmd, bool){
		Model.routeInputMsg,
		Model.routeAgentMsg,
		Model.routeSessionMsg,
		Model.routeTransferMsg,
		Model.routeTickMsg,
		Model.routeViewMsg,
	}
	m.quietKey = false
	for _, route := range routes {
		if next, cmd, ok := route(m, msg); ok {
			if nm, ok := next.(Model); ok && nm.quietKey {
				return nm, cmd // nothing on screen changed: keep the layout
			}
			return syncedModel(next), cmd
		}
	}
	next, cmd := m.forwardToLocalFilePicker(msg)
	return syncedModel(next), cmd
}

// handled marks a message as recognized by a route.
func handled(next tea.Model, cmd tea.Cmd) (tea.Model, tea.Cmd, bool) {
	return next, cmd, true
}

// routeInputMsg handles terminal input: keys, mouse, resize and paste.
func (m Model) routeInputMsg(msg tea.Msg) (tea.Model, tea.Cmd, bool) {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		return handled(m.handleWindowSize(msg))
	case tea.KeyMsg:
		return handled(m.handleKeyMsg(msg))
	case tea.MouseMsg:
		return handled(m.handleMouse(msg))
	case enterDebounceMsg:
		return handled(m.handleEnterDebounce(msg))
	case inputFlushMsg:
		return handled(m.handleInputFlush())
	case PasteMsg:
		return handled(m.handlePaste(msg))
	case ClipboardWriteMsg:
		return handled(m.handleClipboardWrite(msg))
	case ShellResultMsg:
		return handled(m.handleShellResult(msg))
	}
	return m, nil, false
}

// routeAgentMsg handles events from the agent turn running on the worker.
func (m Model) routeAgentMsg(msg tea.Msg) (tea.Model, tea.Cmd, bool) {
	switch msg := sanitizeAgentMsg(msg).(type) {
	case ThinkingDeltaMsg:
		return handled(m.handleThinkingDelta(msg))
	case StreamDeltaMsg:
		return handled(m.handleStreamDelta(msg))
	case StreamDoneMsg:
		return handled(m.handleStreamDone(msg))
	case sessionRecoveredMsg:
		return handled(m.handleSessionRecovered(msg))
	case ToolStatusMsg:
		return handled(m.handleToolStatus(msg))
	case ToolResultMsg:
		return handled(m.handleToolResult(msg))
	case TurnDoneMsg:
		return handled(m.handleTurnDone(msg))
	case suggestionMsg:
		return handled(m.handleSuggestion(msg))
	case sessionPermissionMsg:
		return handled(m.handleSessionPermission(msg))
	case askSendFailedMsg:
		return handled(m.handleAskSendFailed(msg))
	case CompactedMsg:
		return m, nil, true
	case TitledMsg:
		return handled(m.handleTitled(msg))
	case RetryingMsg:
		return handled(m.handleRetrying(msg))
	case AskUserMsg:
		return handled(m.handleAskUser(msg))
	case UndoDoneMsg:
		return handled(m.handleUndoDone(msg))
	case RedoDoneMsg:
		return handled(m.handleRedoDone(msg))
	case HubSyncMsg:
		return handled(m.handleHubSync(msg))
	case ConsultResponseMsg:
		return handled(m.handleConsultResponse(msg))
	case PipelineProgressMsg:
		return handled(m.handlePipelineProgress(msg))
	case BackgroundJobsMsg:
		return handled(m.handleBackgroundJobs(msg))
	}
	return m, nil, false
}

// routeSessionMsg handles results of session, picker and worker requests.
func (m Model) routeSessionMsg(msg tea.Msg) (tea.Model, tea.Cmd, bool) {
	switch msg := msg.(type) {
	case historyBatchMsg:
		return handled(m.handleHistoryBatch(msg))
	case sessionStartedMsg:
		return handled(m.handleSessionStarted(msg))
	case sessionResumedMsg:
		return handled(m.handleSessionResumed(msg))
	case sessionRefreshedMsg:
		return handled(m.handleSessionRefreshed(msg))
	case permissionsAppliedMsg:
		return handled(m.handlePermissionsApplied(msg))
	case qrCodeMsg:
		return handled(m.handleQRCode(msg))
	case BranchDoneMsg:
		return handled(m.handleBranchDone(msg))
	case SessionPickerMsg:
		return handled(m.handleSessionPicker(msg))
	case NodePickerMsg:
		return handled(m.handleNodePicker(msg))
	case accountModelsMsg:
		return handled(m.handleAccountModels(msg))
	case accountSessionMsg:
		return handled(m.handleAccountSession(msg))
	case MCPToolsMsg:
		m.mcpToolNames = msg.Names
		return m, nil, true
	case mcpTrustMsg:
		return handled(m.handleMCPTrust(msg))
	case mcpTrustDecidedMsg:
		return handled(m.handleMCPTrustDecided(msg))
	case GitAvailableMsg:
		m.gitAvailable = msg.Available
		m.gitRepoRoot = msg.RepoRoot
		return m, nil, true
	case UpdateAvailableMsg:
		m.updateAvailable = msg.Latest
		return m, nil, true
	}
	return m, nil, false
}

// routeTransferMsg handles remote and local file browsing and transfers.
func (m Model) routeTransferMsg(msg tea.Msg) (tea.Model, tea.Cmd, bool) {
	switch msg := msg.(type) {
	case remoteFilesMsg:
		return handled(m.handleRemoteFiles(msg))
	case remoteFileCopiedMsg:
		return handled(m.handleRemoteFileCopied(msg))
	case localTransferFilesMsg:
		return handled(m.handleLocalTransferFiles(msg))
	case localFilesUploadedMsg:
		return handled(m.handleLocalFilesUploaded(msg))
	case remoteTransferProgressMsg:
		return handled(m.handleRemoteTransferProgress(msg))
	case localTransferProgressMsg:
		return handled(m.handleLocalTransferProgress(msg))
	}
	return m, nil, false
}

// routeTickMsg handles animation ticks.
func (m Model) routeTickMsg(msg tea.Msg) (tea.Model, tea.Cmd, bool) {
	switch msg := msg.(type) {
	case spinner.TickMsg:
		return handled(m.handleSpinnerTick(msg))
	case thinkTickMsg:
		return handled(m.handleThinkTick(msg))
	case bgSpinTickMsg:
		return handled(m.handleBgSpinTick())
	case quitDisarmMsg:
		return m, nil, true
	case dashboardOpenedMsg:
		return handled(m.handleDashboardOpened(msg))
	case cursorBlinkMsg:
		return handled(m.handleCursorBlink())
	case pickerProgressTickMsg:
		return handled(m.handlePickerProgressTick())
	}
	return m, nil, false
}

// routeViewMsg handles content appended to the chat viewport.
func (m Model) routeViewMsg(msg tea.Msg) (tea.Model, tea.Cmd, bool) {
	switch msg := msg.(type) {
	case AppendViewMsg:
		if msg.Raw != nil {
			m.chatViewport.AppendRaw(msg.Raw, msg.Text)
		} else {
			m.chatViewport.Append(msg.Text)
		}
		return m, nil, true
	case BatchViewMsg:
		for _, line := range msg.Lines {
			m.chatViewport.Append(line)
		}
		return m, nil, true
	case ScrollbackDoneMsg:
		return m, nil, true
	}
	return m, nil, false
}

// forwardToLocalFilePicker passes unrecognized messages to the local file
// picker so its async directory reads (started by filepicker.Init) complete.
func (m Model) forwardToLocalFilePicker(msg tea.Msg) (tea.Model, tea.Cmd) {
	if m.localFilePicker == nil {
		return m, nil
	}
	fp := *m.localFilePicker
	var cmd tea.Cmd
	fp, cmd = fp.Update(msg)
	m.localFilePicker = &fp
	return m, cmd
}

// syncedModel keeps the transcript viewport sized to the screen layout
// after every update.
func syncedModel(next tea.Model) tea.Model {
	if nm, ok := next.(Model); ok {
		return nm.syncViewport()
	}
	return next
}
