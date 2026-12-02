// Copyright (c) 2026 muxd.sh by Bata Labs
// SPDX-License-Identifier: MIT

package tui

import (
	"unicode/utf8"

	tea "github.com/charmbracelet/bubbletea"
)

// maxInputBytes caps the prompt. A paste that would pass it is cut, not
// refused: the first part usually is what was meant, and the person can
// still edit or clear it. It stays well under the worker's 20 MiB message cap.
const maxInputBytes = 1 << 20

// inputCapNotice is shown once each time the prompt fills up.
const inputCapNotice = "The prompt holds at most 1 MiB, so the rest of the pasted text was left out. Attach large files with @path instead."

// fitInput returns the part of text that still fits in the prompt, cut at a
// character boundary, and a notice the first time text is cut.
func (m *Model) fitInput(text string) (string, tea.Cmd) {
	room := maxInputBytes - len(m.input) - len(m.inputBuf)
	if len(text) <= room {
		m.inputCapNotified = false
		return text, nil
	}
	room = max(room, 0)
	for room > 0 && !utf8.RuneStart(text[room]) {
		room--
	}
	text = text[:room]
	if m.inputCapNotified {
		return text, nil
	}
	m.inputCapNotified = true
	return text, PrintToScrollback(m.renderError(inputCapNotice))
}
