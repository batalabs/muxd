// Copyright (c) 2026 muxd.sh by Bata Labs
// SPDX-License-Identifier: MIT

package tui

import (
	"os"
	"strings"
	"time"
	"unicode/utf8"

	tea "github.com/charmbracelet/bubbletea"
)

func (m *Model) dismissCompletions() {
	m.completionOn = false
	m.completionAt = false
	m.completions = nil
	m.completionIdx = 0
}

func (m *Model) refreshAtCompletions() {
	if m.turnActive || m.preparedDraft || strings.HasPrefix(m.input, "/") {
		return
	}
	partial := atTrigger(m.input, m.cursorByte())
	if partial == "" && !strings.Contains(m.input[:m.cursorByte()], "@") {
		if m.completionAt {
			m.dismissCompletions()
		}
		return
	}
	cwd, _ := os.Getwd()
	comps := ComputeAtCompletions(cwd, partial)
	if len(comps) == 0 {
		if m.completionAt {
			m.dismissCompletions()
		}
		return
	}
	m.completions = comps
	m.completionOn = true
	m.completionAt = true
	if m.completionIdx >= len(comps) {
		m.completionIdx = 0
	}
}

func min(a, b int) int {
	if a < b {
		return a
	}
	return b
}

// replaceAtReference replaces the @-token before the cursor with replacement.
func (m *Model) replaceAtReference(replacement string) {
	cur := m.cursorByte()
	partial := atTrigger(m.input, cur)
	if partial == "" {
		m.insertInputAtCursor(replacement)
		return
	}
	at := strings.LastIndex(m.input[:cur], "@")
	if at < 0 {
		m.insertInputAtCursor(replacement)
		return
	}
	before := m.input[:at]
	after := m.input[cur:]
	m.input = before + replacement + " " + after
	m.inputCursor = utf8.RuneCountInString(before + replacement + " ")
}

// cursorByte is the byte offset in m.input of the cursor, which counts runes.
func (m Model) cursorByte() int {
	r := []rune(m.input)
	return len(string(r[:max(0, min(m.inputCursor, len(r)))]))
}

// filterNulls removes null bytes from runes before appending to input.
func filterNulls(runes []rune) string {
	clean := make([]rune, 0, len(runes))
	for _, r := range runes {
		if r != 0 {
			clean = append(clean, r)
		}
	}
	return string(clean)
}

// bufferInput appends text to the input buffer and returns a Cmd that will
// flush the buffer after a short delay. During rapid paste many calls
// accumulate before a single flush — but only ONE tea.Tick is in flight at
// any time, so a 1000-character paste no longer queues 1000 ticks (each of
// which would cost a full Update + View cycle in bubbletea even when the
// flush itself is a no-op).
func (m *Model) bufferInput(text string) tea.Cmd {
	m.inputBuf = append(m.inputBuf, text...)
	m.inputBufSeq++
	if m.inputBufTickPending {
		// The existing tick will pick up the latest buffer content when it fires.
		return nil
	}
	m.inputBufTickPending = true
	return tea.Tick(16*time.Millisecond, func(time.Time) tea.Msg {
		return inputFlushMsg{}
	})
}

// flushInputBuf forces any buffered keystrokes into m.input immediately.
func (m *Model) flushInputBuf() {
	if len(m.inputBuf) > 0 {
		m.insertInputAtCursor(string(m.inputBuf))
		m.inputBuf = m.inputBuf[:0]
		m.resetHistory()
	}
}

func (m *Model) browseHistoryBack() {
	if len(m.history) == 0 {
		return
	}
	if m.historyIdx == -1 {
		m.historyDraft = m.input
		m.historyIdx = len(m.history) - 1
	} else if m.historyIdx > 0 {
		m.historyIdx--
	}
	m.setInput(m.history[m.historyIdx])
}

func (m *Model) browseHistoryForward() {
	if m.historyIdx == -1 {
		return
	}
	if m.historyIdx < len(m.history)-1 {
		m.historyIdx++
		m.setInput(m.history[m.historyIdx])
	} else {
		m.historyIdx = -1
		m.setInput(m.historyDraft)
		m.historyDraft = ""
	}
}

func (m *Model) resetHistory() {
	m.historyIdx = -1
	m.historyDraft = ""
}

func (m *Model) setInput(s string) {
	m.preparedDraft = false
	m.input = s
	m.inputCursor = len([]rune(s))
}

func (m *Model) moveInputCursor(delta int) {
	max := len([]rune(m.input))
	m.inputCursor += delta
	if m.inputCursor < 0 {
		m.inputCursor = 0
	}
	if m.inputCursor > max {
		m.inputCursor = max
	}
}

func (m *Model) moveInputCursorToStart() {
	m.inputCursor = 0
}

func (m *Model) moveInputCursorToEnd() {
	m.inputCursor = len([]rune(m.input))
}

func (m *Model) insertInputAtCursor(s string) {
	if s == "" {
		return
	}
	r := []rune(m.input)
	if m.inputCursor < 0 {
		m.inputCursor = 0
	}
	if m.inputCursor > len(r) {
		m.inputCursor = len(r)
	}
	ins := []rune(s)
	out := make([]rune, 0, len(r)+len(ins))
	out = append(out, r[:m.inputCursor]...)
	out = append(out, ins...)
	out = append(out, r[m.inputCursor:]...)
	m.input = string(out)
	m.inputCursor += len(ins)
	m.refreshAtCompletions()
}

// handleCompletionTab cycles or opens @ / slash completions. Returns true if handled.
func (m *Model) handleCompletionTab() bool {
	if m.completionAt {
		if !m.completionOn || len(m.completions) == 0 {
			m.refreshAtCompletions()
			return true
		}
		m.acceptAtCompletion(m.completions[m.completionIdx])
		return true
	}
	// A slash command name completes into the prompt, ready for arguments.
	if strings.HasPrefix(m.input, "/") && !strings.ContainsAny(m.input, " \n") {
		items, sel := m.menuItems()
		if len(items) > 0 {
			m.setInput(items[min(sel, len(items)-1)] + " ")
			m.dismissCompletions()
		}
		return true
	}
	if strings.HasPrefix(m.input, "/") {
		if !m.completionOn {
			m.completions = ComputeCompletions(m.input, nil)
			if len(m.completions) > 0 {
				m.completionOn = true
				m.completionIdx = 0
				m.setInput(m.completions[0])
			}
		} else if len(m.completions) > 0 {
			m.completionIdx = (m.completionIdx + 1) % len(m.completions)
			m.setInput(m.completions[m.completionIdx])
		}
		return true
	}
	m.refreshAtCompletions()
	return m.completionOn
}

func (m *Model) handleCompletionShiftTab() bool {
	if m.completionAt && m.completionOn && len(m.completions) > 0 {
		m.completionIdx = (m.completionIdx - 1 + len(m.completions)) % len(m.completions)
		return true
	}
	if m.completionOn && len(m.completions) > 0 && strings.HasPrefix(m.input, "/") {
		m.completionIdx = (m.completionIdx - 1 + len(m.completions)) % len(m.completions)
		m.setInput(m.completions[m.completionIdx])
		return true
	}
	return false
}

// handleCompletionUp and handleCompletionDown move the @-file highlight.
// Tab, Enter or a click accepts it; the prompt text is not touched here.
func (m *Model) handleCompletionUp() bool {
	if m.completionAt && m.completionOn && len(m.completions) > 0 {
		m.completionIdx = (m.completionIdx - 1 + len(m.completions)) % len(m.completions)
		return true
	}
	return false
}

func (m *Model) handleCompletionDown() bool {
	if m.completionAt && m.completionOn && len(m.completions) > 0 {
		m.completionIdx = (m.completionIdx + 1) % len(m.completions)
		return true
	}
	return false
}

func (m *Model) deleteInputBeforeCursor() bool {
	r := []rune(m.input)
	if len(r) == 0 || m.inputCursor <= 0 {
		return false
	}
	if m.inputCursor > len(r) {
		m.inputCursor = len(r)
	}
	out := make([]rune, 0, len(r)-1)
	out = append(out, r[:m.inputCursor-1]...)
	out = append(out, r[m.inputCursor:]...)
	m.input = string(out)
	m.inputCursor--
	return true
}

func (m *Model) deleteInputAtCursor() bool {
	r := []rune(m.input)
	if len(r) == 0 {
		return false
	}
	if m.inputCursor < 0 {
		m.inputCursor = 0
	}
	if m.inputCursor >= len(r) {
		return false
	}
	out := make([]rune, 0, len(r)-1)
	out = append(out, r[:m.inputCursor]...)
	out = append(out, r[m.inputCursor+1:]...)
	m.input = string(out)
	return true
}

// acceptAtCompletion puts the highlighted @-path into the prompt. A folder
// stays open for further completion instead of ending with a space.
func (m *Model) acceptAtCompletion(sel string) {
	m.replaceAtReference(sel)
	m.dismissCompletions()
	if !strings.HasSuffix(sel, "/") {
		return
	}
	r := []rune(m.input)
	if m.inputCursor > 0 && m.inputCursor <= len(r) && r[m.inputCursor-1] == ' ' {
		m.input = string(append(r[:m.inputCursor-1:m.inputCursor-1], r[m.inputCursor:]...))
		m.inputCursor--
	}
	m.refreshAtCompletions()
}
