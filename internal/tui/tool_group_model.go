// Copyright (c) 2026 muxd.sh by Bata Labs
// SPDX-License-Identifier: MIT

package tui

// addToolCall puts a finished call in the transcript. It joins the newest
// tool group when that group is still the last block and of the same kind,
// so consecutive reads become one "Explored" summary; otherwise it starts a
// new group block.
func (m Model) addToolCall(c toolCall) Model {
	kind := groupKindOf(c.name)
	last := m.chatViewport.BlockCount() - 1
	if m.groupBlock > 0 && m.groupBlock-1 == last && m.curGroup.mergeable(kind) {
		m.curGroup.calls = append(m.curGroup.calls, c)
	} else {
		m.curGroup = toolGroup{kind: kind, calls: []toolCall{c}}
		m.chatViewport.AppendRaw(toolGroup{}, "")
		m.groupBlock = m.chatViewport.BlockCount()
	}
	return m.redrawGroup()
}

// redrawGroup re-renders the current group into its block.
func (m Model) redrawGroup() Model {
	if m.groupBlock == 0 {
		return m
	}
	g := m.curGroup.clone()
	m.chatViewport.ReplaceRaw(m.groupBlock-1, g, renderToolGroup(g, m.toolWidth()))
	return m
}

// toggleToolDetails shows or hides the details of the newest tool group
// (Ctrl+O). It reports false when there is no group to toggle.
func (m Model) toggleToolDetails() (Model, bool) {
	if m.groupBlock == 0 || len(m.curGroup.calls) == 0 {
		return m, false
	}
	m.curGroup.expanded = !m.curGroup.expanded
	return m.redrawGroup(), true
}

// endToolGroup stops later calls from joining the current group.
func (m Model) endToolGroup() Model {
	m.groupBlock = 0
	m.curGroup = toolGroup{}
	return m
}

// toolWidth is the width tool summaries are drawn at.
func (m Model) toolWidth() int {
	w := m.chatWidth()
	if w <= 0 {
		w = 80
	}
	return max(24, w-2)
}
