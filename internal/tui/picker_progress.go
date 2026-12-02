// Copyright (c) 2026 muxd.sh by Bata Labs
// SPDX-License-Identifier: MIT

package tui

import (
	"fmt"
	"time"

	tea "github.com/charmbracelet/bubbletea"
)

type pickerProgressTickMsg struct{}

func pickerProgressTickCmd() tea.Cmd {
	return tea.Tick(120*time.Millisecond, func(time.Time) tea.Msg { return pickerProgressTickMsg{} })
}

func formatTransferDuration(d time.Duration) string {
	if d <= 0 {
		return "0.0s"
	}
	return fmt.Sprintf("%.1fs", d.Seconds())
}

func formatTransferSpeed(bytes int64, elapsed time.Duration) string {
	if bytes <= 0 || elapsed <= 0 {
		return "0 B/s"
	}
	bps := int(float64(bytes) / elapsed.Seconds())
	return formatBytes(bps) + "/s"
}
