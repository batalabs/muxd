// Copyright (c) 2026 muxd.sh by Bata Labs
// SPDX-License-Identifier: MIT

package tui

import (
	tea "github.com/charmbracelet/bubbletea"

	"github.com/batalabs/muxd/internal/permissions"
)

// nextPermissionMode is the mode Shift+Tab switches to: ask, then
// accept-edits, then full-auto, then ask again. Full-auto is skipped once
// the Hub refused it.
func nextPermissionMode(current string, skipFullAuto bool) string {
	switch permissions.NormalizeMode(current) {
	case permissions.ModeAsk:
		return permissions.ModeAcceptEdits
	case permissions.ModeAcceptEdits:
		if skipFullAuto {
			return permissions.ModeAsk
		}
		return permissions.ModeFullAuto
	default:
		return permissions.ModeAsk
	}
}

// cyclePermissionMode switches to the next permission mode, as /permissions
// would. The footer shows the new mode, so success prints nothing; a
// refusal is printed and the footer goes back.
func (m Model) cyclePermissionMode() (tea.Model, tea.Cmd) {
	next := nextPermissionMode(m.Prefs.PermissionsMode, m.fullAutoRefused)
	model, cmd := m.applyPermissionMode(next)
	if cmd == nil {
		return model, nil
	}
	if updated, ok := model.(Model); ok && updated.Daemon == nil && !updated.hubAccount {
		// Saved with no worker to tell: nothing more to report.
		return updated, nil
	}
	return model, func() tea.Msg {
		msg := cmd()
		if applied, ok := msg.(permissionsAppliedMsg); ok {
			applied.quiet = true
			return applied
		}
		return msg
	}
}
