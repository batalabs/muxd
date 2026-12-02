// Copyright (c) 2026 muxd.sh by Bata Labs
// SPDX-License-Identifier: MIT

package tui

import (
	"strings"
	"testing"
	"unicode/utf8"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
	"github.com/charmbracelet/x/ansi"
	"github.com/muesli/termenv"

	"github.com/batalabs/muxd/internal/domain"
	"github.com/batalabs/muxd/internal/permissions"
)

// eachProfile runs fn with colour off and with true colour, restoring the
// detected profile afterwards.
func eachProfile(t *testing.T, fn func(t *testing.T)) {
	t.Helper()
	old := lipgloss.ColorProfile()
	t.Cleanup(func() { lipgloss.SetColorProfile(old) })
	for _, p := range []struct {
		name string
		p    termenv.Profile
	}{{"no colour", termenv.Ascii}, {"true colour", termenv.TrueColor}} {
		t.Run(p.name, func(t *testing.T) {
			lipgloss.SetColorProfile(p.p)
			fn(t)
		})
	}
}

// assertGutter checks the shared left gutter: nothing but a marker in
// columns 0-1, content from column 2.
func assertGutter(t *testing.T, label, out string) {
	t.Helper()
	for _, line := range strings.Split(out, "\n") {
		plain := ansi.Strip(line)
		if needsGutter(plain) {
			t.Errorf("%s: content in the gutter: %q", label, plain)
		}
		if col := contentColumn(plain); col >= 0 && col < gutterWidth {
			t.Errorf("%s: content starts at column %d: %q", label, col, plain)
		}
	}
}

func TestAlignGutter(t *testing.T) {
	tests := []struct{ in, want string }{
		{"Agent loop canceled.", "  Agent loop canceled."},
		{"• reply text", "• reply text"},
		{"› typed", "› typed"},
		{"  already indented", "  already indented"},
		{"⚠ warning", "⚠ warning"},
		{"•glued", "  •glued"},
		{"", ""},
		{"a\n\nb", "  a\n\n  b"},
	}
	for _, tc := range tests {
		if got := alignGutter(tc.in, 0); got != tc.want {
			t.Errorf("alignGutter(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
	if got := alignGutter("0123456789", 6); ansi.StringWidth(got) != 6 {
		t.Errorf("indented line should be cut to the width, got %q", got)
	}
}

func TestLayout_SharedGutter(t *testing.T) {
	eachProfile(t, func(t *testing.T) {
		for _, width := range []int{110, 60, 40} {
			m := Model{width: width, height: 36, modelLabel: "glm-5.3", history: []string{"x"}, suggestion: "Run the tests",
				Session: &domain.Session{ID: "s", Title: "Fix login"}}
			cases := map[string]string{
				"assistant":  FormatMessageForScrollback(domain.TranscriptMessage{Role: "assistant", Content: "First paragraph that is long enough to wrap at narrow widths.\n\nSecond paragraph.\n\n- item"}, width),
				"user":       FormatMessageForScrollback(domain.TranscriptMessage{Role: "user", Content: "please fix the login page"}, width),
				"tools":      renderToolGroup(toolGroup{kind: groupRun, calls: []toolCall{{name: "bash", input: map[string]any{"command": "ls"}, result: "a\nb"}}}, width),
				"warning":    renderWarning("Context is 90% full.", width),
				"thinking":   renderThinking("reasoning about the problem", width, true),
				"input":      m.renderInputBox(),
				"status":     m.renderHintRow(),
				"welcome":    alignGutter(renderWelcomeCard(welcomeCard{version: "1.0", cwd: "~/p", model: "m"}, width), width),
				"permission": renderPermissionDialog(permRequest{tool: "bash", fields: [][2]string{{"command", "go test"}}}, 0, width),
			}
			for name, out := range cases {
				assertGutter(t, name, out)
			}
			// The first text of the prompt and of the status row sits exactly
			// in column 2, the same column as transcript text.
			for _, name := range []string{"input", "status", "assistant", "user"} {
				for _, line := range strings.Split(ansi.Strip(cases[name]), "\n") {
					if col := contentColumn(line); col >= 0 {
						if col != gutterWidth {
							t.Errorf("width %d: %s starts at column %d: %q", width, name, col, line)
						}
						break
					}
				}
			}
		}
	})
}

func TestViewport_AlignsNotices(t *testing.T) {
	var cv ChatViewport
	cv.Init(60, 10)
	cv.Append("Agent loop canceled.")
	if got := ansi.Strip(cv.blocks[0].rendered); got != "  Agent loop canceled." {
		t.Errorf("notice = %q", got)
	}
}

func TestGlyphsSurviveNoColour(t *testing.T) {
	old := lipgloss.ColorProfile()
	t.Cleanup(func() { lipgloss.SetColorProfile(old) })
	lipgloss.SetColorProfile(termenv.Ascii)
	m := Model{width: 80, input: "hi", inputCursor: 2}
	checks := map[string][2]string{
		"assistant bullet": {FormatMessageForScrollback(domain.TranscriptMessage{Role: "assistant", Content: "hello"}, 80), "• hello"},
		"tool bullet":      {renderToolGroup(toolGroup{kind: groupExplore, calls: []toolCall{{name: "file_read", input: map[string]any{"path": "a.go"}}}}, 80), "• Explored"},
		"tool tree":        {renderToolGroup(toolGroup{kind: groupExplore, calls: []toolCall{{name: "file_read", input: map[string]any{"path": "a.go"}}}}, 80), "└ Read a.go"},
		"prompt":           {m.renderInputBox(), "› hi" + glyphCursor},
		"echo":             {renderUserEcho("hi", 80), "› hi"},
		"warning":          {renderWarning("careful", 80), "⚠ careful"},
	}
	for name, c := range checks {
		if !strings.Contains(c[0], c[1]) {
			t.Errorf("%s: %q missing from %q", name, c[1], c[0])
		}
		if strings.Contains(c[0], "\x1b[") {
			t.Errorf("%s: colour escapes leaked into no-colour output", name)
		}
	}
}

func TestHighlightCode_FollowsColourProfile(t *testing.T) {
	old := lipgloss.ColorProfile()
	t.Cleanup(func() { lipgloss.SetColorProfile(old) })
	tests := []struct {
		p        termenv.Profile
		escape   string
		coloured bool
	}{
		{termenv.TrueColor, "\x1b[38;2;", true},
		{termenv.ANSI256, "\x1b[38;5;", true},
		{termenv.Ascii, "\x1b[", false},
	}
	for _, tc := range tests {
		lipgloss.SetColorProfile(tc.p)
		lines := renderHighlightedCodeBlock("go", "func main() {}", 60)
		got := strings.Join(lines, "\n")
		if strings.Contains(got, tc.escape) != tc.coloured {
			t.Errorf("profile %v: coloured=%v, want %v: %q", tc.p, !tc.coloured, tc.coloured, got)
		}
		if plain := ansi.Strip(got); !strings.Contains(plain, "  1 │ func main() {}") {
			t.Errorf("profile %v: code or gutter lost: %q", tc.p, plain)
		}
	}
}

func TestLineCursor(t *testing.T) {
	if got := withLineCursor("hello", 2); got != "he"+glyphCursor+"llo" {
		t.Errorf("got %q", got)
	}
	if got := withLineCursor("hi", 9); got != "hi"+glyphCursor {
		t.Errorf("past end: %q", got)
	}
	m := Model{width: 60, input: "abc", inputCursor: 1}
	on := ansi.Strip(m.renderInputBox())
	next, cmd := m.handleCursorBlink()
	if cmd == nil {
		t.Error("blink should keep ticking")
	}
	off := ansi.Strip(next.(Model).renderInputBox())
	if !strings.Contains(on, "a"+glyphCursor+"bc") || !strings.Contains(off, "a bc") {
		t.Errorf("on=%q off=%q", on, off)
	}
	if ansi.StringWidth(on) != ansi.StringWidth(off) {
		t.Error("blinking must not shift the text")
	}
	typed, _ := next.(Model).handleKeyMsg(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("d")})
	if typed.(Model).cursorOff {
		t.Error("typing should show the cursor")
	}
}

// scrolledModel is a model whose transcript is taller than the screen,
// scrolled up from the end.
func scrolledModel(t *testing.T) Model {
	t.Helper()
	m := Model{width: 80, height: 24, Session: &domain.Session{ID: "s"}}
	m.chatViewport.Init(80, 10)
	for i := 0; i < 40; i++ {
		m.chatViewport.Append("• line")
	}
	m = m.syncViewport()
	m.chatViewport.vp.ScrollUp(5)
	if !m.scrolledUp() {
		t.Fatal("setup: not scrolled up")
	}
	return m
}

func TestBackToBottomPill(t *testing.T) {
	m := scrolledModel(t)
	if !strings.Contains(ansi.Strip(m.View()), "↓ Back to bottom · esc") {
		t.Fatal("pill not shown while scrolled up")
	}
	tests := []struct {
		name string
		do   func(Model) Model
		want bool // at bottom afterwards
	}{
		{"esc jumps to the bottom", func(m Model) Model {
			n, _ := m.handleKey(tea.KeyMsg{Type: tea.KeyEsc})
			return n.(Model)
		}, true},
		{"end with an empty prompt jumps", func(m Model) Model {
			n, _ := m.handleKey(tea.KeyMsg{Type: tea.KeyEnd})
			return n.(Model)
		}, true},
		{"end with text moves the cursor instead", func(m Model) Model {
			m.input, m.inputCursor = "abc", 0
			n, _ := m.handleKey(tea.KeyMsg{Type: tea.KeyEnd})
			return n.(Model)
		}, false},
		{"clicking the pill jumps", func(m Model) Model {
			l := m.layout()
			x := (l.chatWidth-lipgloss.Width(bottomPillText))/2 + 3
			n, _ := m.handleMouse(tea.MouseMsg{X: x, Y: l.viewportHeight - 1, Action: tea.MouseActionPress, Button: tea.MouseButtonLeft})
			return n.(Model)
		}, true},
		{"clicking elsewhere does not", func(m Model) Model {
			n, _ := m.handleMouse(tea.MouseMsg{X: 0, Y: 0, Action: tea.MouseActionPress, Button: tea.MouseButtonLeft})
			return n.(Model)
		}, false},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := tc.do(scrolledModel(t))
			if got.chatViewport.IsAtBottom() != tc.want {
				t.Errorf("at bottom = %v, want %v", !tc.want, tc.want)
			}
			if tc.want && strings.Contains(ansi.Strip(got.View()), "Back to bottom") {
				t.Error("pill should go once at the bottom")
			}
		})
	}
}

func TestPermissionDialog_UsesGutterAtNarrowWidths(t *testing.T) {
	req, _ := parsePermissionPrompt(permissions.FormatPrompt("file_edit", map[string]any{"path": "a.go", "old_string": "x"}))
	for _, w := range []int{40, 60} {
		assertGutter(t, "dialog", renderPermissionDialog(req, 0, w))
	}
}

// contentColumn is where a plain line's content starts: after the marker
// and its space, or after the leading spaces. It is -1 for blank lines.
func contentColumn(plain string) int {
	if strings.TrimSpace(plain) == "" || isFrameLine(plain) {
		return -1
	}
	trimmed := strings.TrimLeft(plain, " ")
	col := len(plain) - len(trimmed)
	if col == 0 {
		if r, size := utf8.DecodeRuneInString(trimmed); gutterMarkers[r] {
			rest := strings.TrimPrefix(trimmed[size:], glyphCursorStart)
			cursor := 0
			if len(rest) != len(trimmed[size:]) {
				cursor = 1
			}
			return ansi.StringWidth(string(r)) + cursor + len(rest) - len(strings.TrimLeft(rest, " "))
		}
	}
	return col
}
