// Copyright (c) 2026 muxd.sh by Bata Labs
// SPDX-License-Identifier: MIT

package tui

import tea "github.com/charmbracelet/bubbletea"

// key helpers normalize key detection across terminals (Windows often
// reports arrows via String() rather than Type).

func keyIsUp(msg tea.KeyMsg) bool {
	return msg.Type == tea.KeyUp || msg.String() == "up"
}

func keyIsDown(msg tea.KeyMsg) bool {
	return msg.Type == tea.KeyDown || msg.String() == "down"
}

func keyIsTab(msg tea.KeyMsg) bool {
	return msg.Type == tea.KeyTab || msg.String() == "tab"
}

func keyIsShiftTab(msg tea.KeyMsg) bool {
	return msg.Type == tea.KeyShiftTab || msg.String() == "shift+tab"
}

func keyIsSpace(msg tea.KeyMsg) bool {
	if msg.Type == tea.KeySpace {
		return true
	}
	return msg.Type == tea.KeyRunes && len(msg.Runes) == 1 && msg.Runes[0] == ' '
}
