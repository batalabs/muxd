// Copyright (c) 2026 muxd.sh by Bata Labs
// SPDX-License-Identifier: MIT

package tui

import (
	"fmt"
	"strings"

	tea "github.com/charmbracelet/bubbletea"
)

func (m Model) handleRemoteFiles(msg remoteFilesMsg) (tea.Model, tea.Cmd) {
	if m.remoteFilePicker == nil {
		return m, nil
	}
	m.remoteFilePicker.loading = false
	m.remoteFilePicker.loadingLabel = ""
	m.remoteFilePicker.loadingFrame = 0
	if msg.err != nil {
		return m, PrintToScrollback(m.renderError("Remote browse failed: " + msg.err.Error()))
	}
	m.remoteFilePicker.path = msg.path
	m.remoteFilePicker.entries = msg.entries
	m.remoteFilePicker.idx = 0
	m.remoteFilePicker.top = 0
	m.remoteFilePicker.selected = map[string]bool{}
	return m, nil
}

func (m Model) handleRemoteFileCopied(msg remoteFileCopiedMsg) (tea.Model, tea.Cmd) {
	if m.remoteFilePicker != nil {
		m.remoteFilePicker.loading = false
		m.remoteFilePicker.loadingLabel = ""
		m.remoteFilePicker.loadingFrame = 0
		m.remoteFilePicker.transferDone = true
		m.remoteFilePicker.transferGot = append([]string(nil), msg.localPaths...)
		m.remoteFilePicker.transferErrs = append([]string(nil), msg.errs...)
		m.remoteFilePicker.transferBytes = msg.totalBytes
		m.remoteFilePicker.transferElapsed = msg.elapsed
		m.remoteFilePicker.transferDoneN = len(msg.localPaths) + len(msg.errs)
		m.remoteFilePicker.transferFailedN = len(msg.errs)
		m.remoteFilePicker.transferCurrent = ""
	}
	if len(msg.localPaths) == 0 && len(msg.errs) > 0 {
		return m, PrintToScrollback(m.renderError("Remote copy failed: " + strings.Join(msg.errs, "; ")))
	}
	if m.remoteCopyAttach {
		m.pendingAttachments = append(m.pendingAttachments, msg.localPaths...)
		text := fmt.Sprintf("Copied and attached %d file(s).", len(msg.localPaths))
		if len(msg.errs) > 0 {
			text += " Some failed: " + strings.Join(msg.errs, "; ")
		}
		return m, PrintToScrollback(WelcomeStyle.Render(text))
	}
	text := fmt.Sprintf("Copied %d file(s) to local workspace.", len(msg.localPaths))
	if len(msg.errs) > 0 {
		text += " Some failed: " + strings.Join(msg.errs, "; ")
	}
	return m, PrintToScrollback(WelcomeStyle.Render(text))
}

func (m Model) handleLocalTransferFiles(msg localTransferFilesMsg) (tea.Model, tea.Cmd) {
	if m.localTransferPicker == nil {
		return m, nil
	}
	m.localTransferPicker.loading = false
	m.localTransferPicker.loadingLabel = ""
	m.localTransferPicker.loadingFrame = 0
	if msg.err != nil {
		return m, PrintToScrollback(m.renderError("Local browse failed: " + msg.err.Error()))
	}
	m.localTransferPicker.path = msg.path
	m.localTransferPicker.entries = msg.entries
	m.localTransferPicker.idx = 0
	m.localTransferPicker.top = 0
	m.localTransferPicker.selected = map[string]bool{}
	return m, nil
}

func (m Model) handleLocalFilesUploaded(msg localFilesUploadedMsg) (tea.Model, tea.Cmd) {
	if m.localTransferPicker != nil {
		m.localTransferPicker.loading = false
		m.localTransferPicker.loadingLabel = ""
		m.localTransferPicker.loadingFrame = 0
		m.localTransferPicker.transferDone = true
		m.localTransferPicker.transferGot = append([]string(nil), msg.remotePaths...)
		m.localTransferPicker.transferErrs = append([]string(nil), msg.errs...)
		m.localTransferPicker.transferBytes = msg.totalBytes
		m.localTransferPicker.transferElapsed = msg.elapsed
		m.localTransferPicker.transferDoneN = len(msg.remotePaths) + len(msg.errs)
		m.localTransferPicker.transferFailedN = len(msg.errs)
		m.localTransferPicker.transferCurrent = ""
	}
	if len(msg.remotePaths) == 0 && len(msg.errs) > 0 {
		return m, PrintToScrollback(m.renderError("Remote upload failed: " + strings.Join(msg.errs, "; ")))
	}
	text := fmt.Sprintf("Uploaded %d file(s) to remote host.", len(msg.remotePaths))
	if len(msg.errs) > 0 {
		text += " Some failed: " + strings.Join(msg.errs, "; ")
	}
	return m, PrintToScrollback(WelcomeStyle.Render(text))
}

func (m Model) handleRemoteTransferProgress(msg remoteTransferProgressMsg) (tea.Model, tea.Cmd) {
	if m.remoteFilePicker == nil {
		return m, nil
	}
	m.remoteFilePicker.transferCurrent = msg.currentFile
	m.remoteFilePicker.transferDoneN = msg.done
	m.remoteFilePicker.transferFailedN = msg.failed
	m.remoteFilePicker.transferBytes = msg.totalBytes
	m.remoteFilePicker.transferElapsed = msg.elapsed
	return m, nil
}

func (m Model) handleLocalTransferProgress(msg localTransferProgressMsg) (tea.Model, tea.Cmd) {
	if m.localTransferPicker == nil {
		return m, nil
	}
	m.localTransferPicker.transferCurrent = msg.currentFile
	m.localTransferPicker.transferDoneN = msg.done
	m.localTransferPicker.transferFailedN = msg.failed
	m.localTransferPicker.transferBytes = msg.totalBytes
	m.localTransferPicker.transferElapsed = msg.elapsed
	return m, nil
}
