// Copyright (c) 2026 muxd.sh by Bata Labs
// SPDX-License-Identifier: MIT

package tui

import (
	tea "github.com/charmbracelet/bubbletea"
)

// DashboardOpener opens the Hub dashboard in a browser. sharedHubURL is the
// shared Hub's HTTPS address, or "" for the built-in Hub, whose dashboard
// is opened signed in with a one-time link that must never be shown.
type DashboardOpener func(sharedHubURL string) error

// SetDashboardOpener sets how F4 and /dashboard open the dashboard. The
// terminal's launcher injects it so the TUI does not depend on the Hub
// roles. Call this before passing the model to tea.NewProgram.
func (m *Model) SetDashboardOpener(open DashboardOpener) {
	m.dashboardOpener = open
}

// dashboardOpenedMsg reports how opening the dashboard went.
type dashboardOpenedMsg struct {
	url string // the shared Hub address, "" for the built-in Hub
	err error
}

// openDashboard opens the dashboard off the Update loop.
func (m Model) openDashboard() (tea.Model, tea.Cmd) {
	open := m.dashboardOpener
	if open == nil {
		return m, PrintToScrollback(FooterMeta.Render("The dashboard can't be opened from here. Run muxd dashboard in a terminal."))
	}
	url := m.hubBaseURL
	m.pendingWork = "Opening the dashboard…"
	return m, func() tea.Msg {
		return dashboardOpenedMsg{url: url, err: open(url)}
	}
}

// handleDashboardOpened prints a one-line notice. On failure it names the
// shared Hub's address to open by hand, or the muxd dashboard command for
// the built-in Hub, never the one-time sign-in link.
func (m Model) handleDashboardOpened(msg dashboardOpenedMsg) (tea.Model, tea.Cmd) {
	m.pendingWork = ""
	if msg.err == nil {
		text := "Opened the dashboard in your browser."
		if msg.url != "" {
			text = "Opened the dashboard at " + msg.url + " in your browser."
		}
		return m, PrintToScrollback(FooterMeta.Render(text))
	}
	next := "Run muxd dashboard in a terminal to try again."
	if msg.url != "" {
		next = "Open " + msg.url + " in your browser."
	}
	return m, PrintToScrollback(m.renderError("Could not open the dashboard: " + msg.err.Error() + ". " + next))
}
