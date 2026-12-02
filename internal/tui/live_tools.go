// Copyright (c) 2026 muxd.sh by Bata Labs
// SPDX-License-Identifier: MIT

package tui

import (
	"fmt"
	"strings"
	"time"
)

// runningTool is a tool call that started but has not reported a result.
// Its input is kept so the finished call can be drawn as "● Title(args)".
type runningTool struct {
	name    string
	input   map[string]any
	started time.Time
}

// startTool records a tool call that began running.
func (m *Model) startTool(name string, input map[string]any) {
	m.runningTools = append(m.runningTools, runningTool{name: name, input: input, started: time.Now()})
}

// finishTool removes the oldest running call with this name and returns its
// input. Tools may run in parallel, so calls are matched first-in first-out.
func (m *Model) finishTool(name string) map[string]any {
	for i, t := range m.runningTools {
		if t.name == name {
			m.runningTools = append(m.runningTools[:i:i], m.runningTools[i+1:]...)
			return t.input
		}
	}
	return nil
}

// renderRunningTools draws the calls still in flight: a spinner, the call,
// and the elapsed time once it passes two seconds.
func (m Model) renderRunningTools(width int) string {
	if len(m.runningTools) == 0 {
		return ""
	}
	var lines []string
	for _, t := range m.runningTools {
		line := renderToolHeader(t.name, t.input, toolRunning, m.workTick, width-8)
		if secs := int(time.Since(t.started).Seconds()); secs >= 2 {
			line += dimStyle.Render(fmt.Sprintf(" · %ds", secs))
		}
		lines = append(lines, line)
	}
	return strings.Join(lines, "\n")
}
