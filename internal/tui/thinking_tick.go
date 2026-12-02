// Copyright (c) 2026 muxd.sh by Bata Labs
// SPDX-License-Identifier: MIT

package tui

import (
	"time"

	tea "github.com/charmbracelet/bubbletea"
)

const thinkTickInterval = 120 * time.Millisecond

// thinkTickMsg carries the generation of the chain that scheduled it, so a
// tick still in flight from before a turn restarted ends instead of running
// alongside the new chain.
type thinkTickMsg struct{ gen int }

func thinkTickCmd(gen int) tea.Cmd {
	return tea.Tick(thinkTickInterval, func(time.Time) tea.Msg { return thinkTickMsg{gen: gen} })
}

// startThinkTick begins a new working-indicator tick chain and retires any
// earlier one.
func (m *Model) startThinkTick() tea.Cmd {
	m.thinkGen++
	return thinkTickCmd(m.thinkGen)
}
