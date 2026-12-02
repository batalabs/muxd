// Copyright (c) 2026 muxd.sh by Bata Labs
// SPDX-License-Identifier: MIT

package tui

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"

	tea "github.com/charmbracelet/bubbletea"
)

// handleAttachCommand manages files queued for the next message.
func (m Model) handleAttachCommand(clean string) (tea.Model, tea.Cmd) {
	arg := strings.TrimSpace(strings.TrimPrefix(clean, "/attach"))
	if arg == "" || strings.EqualFold(arg, "pick") {
		cwd := MustGetwd()
		m.localFilePicker = newLocalFilePicker(cwd, m.height)
		m.localFilePickerMode = "attach"
		return m, m.localFilePicker.Init()
	}
	if strings.EqualFold(arg, "list") {
		if len(m.pendingAttachments) == 0 {
			return m, PrintToScrollback(FooterMeta.Render("No pending attachments. Use /attach (picker) or /attach <path>."))
		}
		lines := []string{FooterHead.Render("Pending Attachments")}
		for _, p := range m.pendingAttachments {
			lines = append(lines, FooterMeta.Render("  "+p))
		}
		lines = append(lines, FooterMeta.Render("  (next message will include these files)"))
		return m, PrintToScrollback(strings.Join(lines, "\n"))
	}
	if strings.EqualFold(arg, "clear") {
		m.pendingAttachments = nil
		return m, PrintToScrollback(WelcomeStyle.Render("Cleared pending attachments."))
	}
	cwd := MustGetwd()
	path := resolveAttachPath(arg, cwd)
	if path == "" {
		return m, PrintToScrollback(m.renderError("Usage: /attach <file-path>"))
	}
	info, err := os.Stat(path)
	if err != nil {
		return m, PrintToScrollback(m.renderError("Attachment not found: " + path))
	}
	if info.IsDir() {
		return m, PrintToScrollback(m.renderError("Cannot attach a directory: " + path))
	}
	for _, p := range m.pendingAttachments {
		if p == path {
			return m, PrintToScrollback(FooterMeta.Render("Already attached: " + filepath.Base(path)))
		}
	}
	m.pendingAttachments = append(m.pendingAttachments, path)
	msg := fmt.Sprintf("Attached %s (will be included with next message).", filepath.Base(path))
	return m, PrintToScrollback(WelcomeStyle.Render(msg))
}

// handleTransferCommand opens the remote or local file transfer picker.
func (m Model) handleTransferCommand(parts []string) (tea.Model, tea.Cmd) {
	if len(parts) < 2 {
		return m, PrintToScrollback(m.renderError("Usage: /transfer <remote|local>"))
	}
	if m.Daemon == nil {
		return m, PrintToScrollback(m.renderError("No worker connection available."))
	}
	target := strings.ToLower(strings.TrimSpace(parts[1]))
	switch target {
	case "remote":
		m.remoteFilePicker = NewRemoteFilePicker()
		m.remoteCopyAttach = false
		m.remoteFilePicker.loading = true
		m.remoteFilePicker.loadingLabel = "Loading"
		m.remoteFilePicker.loadingFrame = 0
		return m, tea.Batch(pickerProgressTickCmd(), loadRemoteFilesCmd(m.Daemon, m.remoteFilePicker.path))
	case "local":
		cwd := MustGetwd()
		m.localTransferPicker = NewLocalTransferPicker(cwd)
		m.localTransferPicker.loading = true
		m.localTransferPicker.loadingLabel = "Loading"
		m.localTransferPicker.loadingFrame = 0
		return m, tea.Batch(pickerProgressTickCmd(), loadLocalTransferFilesCmd(cwd))
	default:
		return m, PrintToScrollback(m.renderError("Usage: /transfer <remote|local>"))
	}
}
