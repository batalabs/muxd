// Copyright (c) 2026 muxd.sh by Bata Labs
// SPDX-License-Identifier: MIT

package tui

import "strings"

// renderStatus returns the one-line status above the input: copy mode, the
// working indicator while a turn runs, worker requests in flight, or
// background jobs. It is empty when there is nothing to report.
func (m Model) renderStatus() string {
	if m.copyMode {
		return CopyModeStyle.Render(" COPY MODE ") + FooterMeta.Render("  scroll or ↑↓ to navigate · click+drag to select · Ctrl+S or Esc to exit")
	}
	if m.sel.note != "" {
		return accentStyle.Render("✓ "+m.sel.note) + FooterMeta.Render(" to the clipboard · drag past the edge to scroll · Esc to clear")
	}
	if m.turnActive {
		return m.renderWorking(m.width)
	}
	if m.pendingWork != "" {
		return accentStyle.Render(workFrames[m.workTick%len(workFrames)]) + " " + mutedStyle.Render(m.pendingWork)
	}
	if len(m.bgRunningJobs) > 0 {
		frame := bgSpinFrames[m.bgSpinFrame%len(bgSpinFrames)]
		return ThinkingStyle.Render(frame + " " + m.buildBackgroundStatus())
	}
	return ""
}

// renderLive is the area between the transcript and the input: tool calls
// still running, then the status line.
func (m Model) renderLive() string {
	var parts []string
	if m.turnActive {
		if tools := m.renderRunningTools(m.chatWidth()); tools != "" {
			parts = append(parts, tools+"\n")
		}
	}
	if s := m.renderStatus(); s != "" {
		parts = append(parts, s)
	}
	return strings.Join(parts, "\n")
}

// renderBottom is the input area: the permission dialog when a tool needs
// approval, otherwise the input box (under the agent's question, if any).
func (m Model) renderBottom() string {
	if req, ok := m.permission(); ok {
		return renderPermissionDialog(req, m.permChoice, m.width)
	}
	if m.mcpTrust != nil {
		return renderMCPTrustDialog(m.mcpTrust, m.mcpTrustChoice, m.width)
	}
	if m.pendingAsk && strings.TrimSpace(m.askPrompt) != "" {
		return renderQuestionBox(m.askPrompt, m.width) + "\n" + m.renderInput()
	}
	return m.renderInput()
}

// lineCount is how many terminal lines s occupies.
func lineCount(s string) int {
	return strings.Count(s, "\n") + 1
}
