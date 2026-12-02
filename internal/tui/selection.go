// Copyright (c) 2026 muxd.sh by Bata Labs
// SPDX-License-Identifier: MIT

package tui

import (
	"strconv"
	"strings"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/x/ansi"
)

// textSelection is a drag selection in the transcript. Positions are in
// transcript content (line, cell column), not screen rows, so a selection
// keeps its place while the view scrolls. Dragging past the top or bottom
// edge scrolls, so a selection can be longer than one screen.
type textSelection struct {
	dragging   bool
	shown      bool // a finished selection, highlighted until the next click or key
	anchorLine int
	anchorCol  int
	headLine   int
	headCol    int
	note       string // status line text after copying
}

// selectionOn and selectionOff draw a selection in reverse video. They are
// written directly: reverse video is not a colour, so the highlight shows
// with colours off (NO_COLOR) too, where lipgloss would drop the style.
const (
	selectionOn  = "\x1b[7m"
	selectionOff = "\x1b[27m"
)

// ordered returns the selection's start and end, start first.
func (s textSelection) ordered() (startLine, startCol, endLine, endCol int) {
	if s.headLine < s.anchorLine || (s.headLine == s.anchorLine && s.headCol < s.anchorCol) {
		return s.headLine, s.headCol, s.anchorLine, s.anchorCol
	}
	return s.anchorLine, s.anchorCol, s.headLine, s.headCol
}

// span returns the selected cells of content line i as [from, to), and
// whether the line is in the selection at all.
func (s textSelection) span(i, width int) (int, int, bool) {
	if !s.dragging && !s.shown {
		return 0, 0, false
	}
	sl, sc, el, ec := s.ordered()
	if i < sl || i > el {
		return 0, 0, false
	}
	from, to := 0, width
	if i == sl {
		from = sc
	}
	if i == el {
		to = ec + 1
	}
	return from, min(to, width), from < to
}

// transcriptTop is the screen row of the transcript's first line.
func (m Model) transcriptTop() int {
	if m.layout().banner != "" {
		return 1
	}
	return 0
}

// transcriptPoint maps a screen cell to a transcript (line, column),
// clamping rows above or below the transcript to its edges.
func (m Model) transcriptPoint(x, y int) (int, int) {
	l := m.layout()
	row := min(max(y-m.transcriptTop(), 0), l.viewportHeight-1)
	return m.chatViewport.vp.YOffset + row, min(max(x, 0), l.chatWidth-1)
}

// inTranscript reports whether a screen cell is on the transcript.
func (m Model) inTranscript(x, y int) bool {
	l := m.layout()
	top := m.transcriptTop()
	return x >= 0 && x < l.chatWidth && y >= top && y < top+l.viewportHeight
}

// handleSelectionMouse runs a drag selection: press starts it, motion
// extends it and scrolls at the edges, release copies the text. It reports
// whether it used the event.
func (m Model) handleSelectionMouse(msg tea.MouseMsg) (Model, tea.Cmd, bool) {
	switch {
	case msg.Action == tea.MouseActionPress && msg.Button == tea.MouseButtonLeft:
		if !m.inTranscript(msg.X, msg.Y) {
			m.sel = textSelection{}
			return m, nil, false
		}
		line, col := m.transcriptPoint(msg.X, msg.Y)
		m.sel = textSelection{dragging: true, anchorLine: line, anchorCol: col, headLine: line, headCol: col}
		return m, nil, true
	case msg.Action == tea.MouseActionMotion && m.sel.dragging:
		l := m.layout()
		top := m.transcriptTop()
		// The first and last transcript rows scroll, since the pointer
		// cannot leave the top of the window.
		switch {
		case msg.Y <= top:
			m.chatViewport.vp.ScrollUp(1)
		case msg.Y >= top+l.viewportHeight-1:
			m.chatViewport.vp.ScrollDown(1)
		}
		m.chatViewport.userScrolled = !m.chatViewport.vp.AtBottom()
		m.sel.headLine, m.sel.headCol = m.transcriptPoint(msg.X, msg.Y)
		return m, nil, true
	case msg.Action == tea.MouseActionRelease && m.sel.dragging:
		if m.sel.anchorLine == m.sel.headLine && m.sel.anchorCol == m.sel.headCol {
			m.sel = textSelection{} // a click, not a drag
			return m, nil, true
		}
		m.sel.dragging, m.sel.shown = false, true
		text := m.selectedText()
		if text == "" {
			m.sel = textSelection{}
			return m, nil, true
		}
		lines := strings.Count(text, "\n") + 1
		m.sel.note = "Copied " + strconv.Itoa(lines) + " line" + map[bool]string{true: "", false: "s"}[lines == 1]
		return m, quietClipboardCmd(text), true
	}
	return m, nil, false
}

// selectedText returns the selection as plain text: styles removed, the
// transcript's left gutter and trailing spaces trimmed.
func (m Model) selectedText() string {
	lines := m.chatViewport.lines
	width := m.chatViewport.vp.Width
	sl, _, el, _ := m.sel.ordered()
	var out []string
	for i := max(sl, 0); i <= el && i < len(lines); i++ {
		from, to, ok := m.sel.span(i, width)
		if !ok {
			out = append(out, "")
			continue
		}
		out = append(out, strings.TrimRight(ansi.Strip(ansi.Cut(lines[i], from, to)), " "))
	}
	// Drop the gutter every transcript line starts with.
	gutter := -1
	for _, line := range out {
		if strings.TrimSpace(line) == "" {
			continue
		}
		lead := len(line) - len(strings.TrimLeft(line, " "))
		if gutter < 0 || lead < gutter {
			gutter = lead
		}
	}
	for i, line := range out {
		if gutter > 0 && len(line) >= gutter {
			out[i] = line[gutter:]
		}
	}
	return strings.Trim(strings.Join(out, "\n"), "\n")
}

// highlightSelection draws the selection over the visible transcript rows.
func (m Model) highlightSelection(view string) string {
	if !m.sel.dragging && !m.sel.shown {
		return view
	}
	rows := strings.Split(view, "\n")
	width := m.chatViewport.vp.Width
	for r := range rows {
		from, to, ok := m.sel.span(m.chatViewport.vp.YOffset+r, width)
		if !ok {
			continue
		}
		row := rows[r]
		rowWidth := ansi.StringWidth(row)
		to = min(to, max(rowWidth, from+1))
		plain := ansi.Strip(ansi.Cut(row, from, to))
		if plain == "" {
			plain = " "
		}
		rows[r] = ansi.Cut(row, 0, from) + selectionOn + plain + selectionOff + ansi.Cut(row, to, rowWidth)
	}
	return strings.Join(rows, "\n")
}

// quietClipboardCmd copies text; the status line already says so, so
// success adds nothing to the transcript.
func quietClipboardCmd(text string) tea.Cmd {
	write := WriteClipboardCmd(text)
	return func() tea.Msg {
		msg := write()
		if written, ok := msg.(ClipboardWriteMsg); ok && written.OK {
			return nil
		}
		return msg
	}
}
