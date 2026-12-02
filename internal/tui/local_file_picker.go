// Copyright (c) 2026 muxd.sh by Bata Labs
// SPDX-License-Identifier: MIT

package tui

import (
	"path/filepath"
	"strings"

	"github.com/charmbracelet/bubbles/filepicker"
	tea "github.com/charmbracelet/bubbletea"
)

func newLocalFilePicker(startDir string, height int) *filepicker.Model {
	fp := filepicker.New()
	if startDir == "" {
		startDir = "."
	}
	fp.CurrentDirectory = startDir
	fp.ShowHidden = false
	fp.FileAllowed = true
	fp.DirAllowed = false
	fp.ShowPermissions = false
	fp.SetHeight(max(8, height-8))
	return &fp
}

func renderLocalFilePicker(fp filepicker.Model, width int) string {
	var b strings.Builder
	b.WriteString(FooterHead.Render("Attach File (Local)"))
	b.WriteString("\n")
	b.WriteString(FooterMeta.Render("  Enter=open/select  Backspace=up dir  Esc=cancel"))
	b.WriteString("\n\n")
	b.WriteString(fp.View())
	return b.String()
}

func (m Model) handleLocalFilePickerKey(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	if msg.Type == tea.KeyEsc || msg.Type == tea.KeyCtrlC {
		m.localFilePicker = nil
		m.localFilePickerMode = ""
		return m, nil
	}
	fp := *m.localFilePicker
	var cmd tea.Cmd
	fp, cmd = fp.Update(msg)
	if ok, path := fp.DidSelectFile(msg); ok {
		path = filepath.Clean(path)
		m.localFilePicker = nil
		m.localFilePickerMode = ""
		for _, p := range m.pendingAttachments {
			if p == path {
				return m, PrintToScrollback(FooterMeta.Render("Already attached: " + filepath.Base(path)))
			}
		}
		m.pendingAttachments = append(m.pendingAttachments, path)
		return m, PrintToScrollback(WelcomeStyle.Render("Attached " + filepath.Base(path) + "."))
	}
	m.localFilePicker = &fp
	return m, cmd
}
