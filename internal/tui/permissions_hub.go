// Copyright (c) 2026 muxd.sh by Bata Labs
// SPDX-License-Identifier: MIT

package tui

import (
	"strings"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/batalabs/muxd/internal/permissions"
)

// setHubSessionPermissions changes the permission mode of the current Hub
// session only. A shared worker's saved mode belongs to whoever runs it, so
// the Hub allows a session override: accept-edits or full-auto (full-auto
// for the owner and admins), and ask clears the override back to the
// worker's own mode. Nothing is saved in local preferences.
func (m Model) setHubSessionPermissions(mode string) (tea.Model, tea.Cmd) {
	if m.Session == nil || m.Daemon == nil {
		return m, PrintToScrollback(m.renderError("Connect to a worker first; /permissions then changes this session."))
	}
	override := mode
	if mode == permissions.ModeAsk {
		override = ""
	}
	d, sessionID, prev := m.Daemon, m.Session.ID, m.Prefs.PermissionsMode
	// Show the new mode in the status row now; a refusal restores it.
	m.Prefs.PermissionsMode = mode
	m.pendingWork = "Applying the permission mode to this session…"
	return m, func() tea.Msg {
		err := d.SetSessionPermissionMode(sessionID, override)
		return permissionsAppliedMsg{mode: mode, prevMode: prev, err: err, session: true}
	}
}

// handleHubSessionPermissions reports the Hub's answer to a session change.
func (m Model) handleHubSessionPermissions(msg permissionsAppliedMsg) (tea.Model, tea.Cmd) {
	if msg.err == nil {
		if msg.quiet {
			return m, nil
		}
		text := "Permission mode for this session: " + msg.mode + ". The worker's own setting is unchanged."
		if msg.mode == permissions.ModeAsk {
			text = "This session uses the worker's own permission mode again."
		}
		return m, PrintToScrollback(WelcomeStyle.Render(text))
	}
	if m.Prefs.PermissionsMode == msg.mode {
		m.Prefs.PermissionsMode = msg.prevMode
	}
	text := msg.err.Error()
	// The Hub's own message is the useful part: who may use full-auto.
	if _, after, ok := strings.Cut(text, "HTTP 403: "); ok {
		text = after
	}
	return m, PrintToScrollback(m.renderError("Could not change this session's permission mode: " + text))
}
