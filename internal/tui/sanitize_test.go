// Copyright (c) 2026 muxd.sh by Bata Labs
// SPDX-License-Identifier: MIT

package tui

import (
	"reflect"
	"strings"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
	"github.com/charmbracelet/x/ansi"

	"github.com/batalabs/muxd/internal/diff"
	"github.com/batalabs/muxd/internal/domain"
	"github.com/batalabs/muxd/internal/permissions"
)

// hostile holds sequences untrusted text must never get to the terminal.
var hostile = []string{
	"\x1b]52;c;cm0gLXJmIH4=\x07", // OSC 52 clipboard write
	"\x1b]0;pwned\x07",           // window title
	"\x1b[2J",                    // clear screen
	"\x1b[10;10H",                // cursor move
	"\x1b[8m",                    // conceal
	"\x1bP+q544e\x1b\\",          // DCS query
	"\u009b2J",                   // C1 CSI
}

func TestSanitizeText(t *testing.T) {
	tests := []struct {
		name string
		in   string
		want string
	}{
		{"plain text unchanged", "hello wörld 漢 🙂", "hello wörld 漢 🙂"},
		{"keeps newlines and tabs", "a\n\tb", "a\n\tb"},
		{"strips OSC 52", "x\x1b]52;c;Zm9v\x07y", "xy"},
		{"strips OSC with ST", "x\x1b]0;t\x1b\\y", "xy"},
		{"strips CSI", "a\x1b[2Jb\x1b[31mc\x1b[0m", "abc"},
		{"strips bare controls", "a\rb\bc\x07d\x7fe", "abcde"},
		{"strips C1 controls", "a\u009b2Jb\u0085c", "a2Jbc"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := sanitizeText(tc.in); got != tc.want {
				t.Errorf("sanitizeText(%q) = %q, want %q", tc.in, got, tc.want)
			}
		})
	}
}

func TestSanitizeToolResult(t *testing.T) {
	tests := []struct {
		name string
		in   string
		want string
	}{
		{"plain result unchanged", "ok", "ok"},
		{"keeps the diff sentinel", "Edited main.go" + diff.DiffSentinel + "+a\n-b", "Edited main.go" + diff.DiffSentinel + "+a\n-b"},
		{"strips escapes on both sides", "Edited\x1b[2J x" + diff.DiffSentinel + "+a\x07b", "Edited x" + diff.DiffSentinel + "+ab"},
		{"strips a lone NUL", "a\x00b", "ab"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := sanitizeToolResult(tc.in); got != tc.want {
				t.Errorf("sanitizeToolResult(%q) = %q, want %q", tc.in, got, tc.want)
			}
		})
	}
}

func TestFilterFrame(t *testing.T) {
	styled := lipgloss.NewStyle().Bold(true).Foreground(lipgloss.Color("#FF0000")).Render("ok")
	link := ansi.SetHyperlink("https://example.com/a_(b)") + "x" + ansi.ResetHyperlink()
	tests := []struct {
		name string
		in   string
		want string
	}{
		{"keeps SGR", styled, styled},
		{"keeps https links", link, link},
		{"drops javascript links", ansi.SetHyperlink("javascript:alert(1)") + "x", "x"},
		{"drops file links", ansi.SetHyperlink("file:///c:/evil.exe") + "x", "x"},
		{"drops OSC 52", "a\x1b]52;c;Zm9v\x07b", "ab"},
		{"drops title", "a\x1b]0;t\x1b\\b", "ab"},
		{"drops cursor moves", "a\x1b[2J\x1b[H\x1b[?25lb", "ab"},
		{"drops DCS", "a\x1bP+q\x1b\\b", "ab"},
		{"drops two-byte escapes", "a\x1bcb", "ab"},
		{"drops C1 and CR", "a\u009b2J\rb", "a2Jb"},
		{"drops unterminated OSC", "a\x1b]52;c;Zm9v", "a"},
		{"keeps newlines and wide runes", "漢\n🙂\tx", "漢\n🙂\tx"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := filterFrame(tc.in); got != tc.want {
				t.Errorf("filterFrame(%q) = %q, want %q", tc.in, got, tc.want)
			}
		})
	}
}

func TestSafeLinkURL(t *testing.T) {
	tests := []struct {
		url  string
		want bool
	}{
		{"https://example.com", true},
		{"HTTP://example.com/x?y=1", true},
		{"javascript:alert(1)", false},
		{"file:///etc/passwd", false},
		{"https://a\x1b]0;x\x07", false},
		{"https://a\x07b", false},
		{"https://a b", false},
		{"", false},
	}
	for _, tc := range tests {
		if got := safeLinkURL(tc.url); got != tc.want {
			t.Errorf("safeLinkURL(%q) = %v, want %v", tc.url, got, tc.want)
		}
	}
}

func TestSanitizeMessage_CopiesBlocks(t *testing.T) {
	orig := domain.TranscriptMessage{Role: "assistant", Blocks: []domain.ContentBlock{
		{Type: "tool_use", ToolName: "bash", ToolInput: map[string]any{"command": "ls\x1b[8m; rm -rf ~"}},
	}}
	got := sanitizeMessage(orig)
	if got.Blocks[0].ToolInput["command"] != "ls; rm -rf ~" {
		t.Errorf("tool input = %q", got.Blocks[0].ToolInput["command"])
	}
	if orig.Blocks[0].ToolInput["command"] != "ls\x1b[8m; rm -rf ~" {
		t.Error("sanitizeMessage changed the original message")
	}
}

// TestModel_View_UntrustedTextCannotEscape feeds hostile sequences through
// every agent channel and checks none of them reaches the frame.
func TestModel_View_UntrustedTextCannotEscape(t *testing.T) {
	bad := strings.Join(hostile, "")
	tests := []struct {
		name string
		msgs func() []any
	}{
		{"assistant reply", func() []any {
			return []any{StreamDeltaMsg{Text: "hi " + bad + " [x](javascript:alert(1)) " + bad}, StreamDoneMsg{}}
		}},
		{"thinking", func() []any {
			return []any{ThinkingDeltaMsg{Text: "think " + bad + "\n\n"}, StreamDoneMsg{}}
		}},
		{"running tool", func() []any {
			return []any{ToolStatusMsg{Name: "bash" + bad, Input: map[string]any{"command": "ls " + bad}}}
		}},
		{"tool result", func() []any {
			return []any{
				ToolStatusMsg{Name: "bash", Input: map[string]any{"command": "ls"}},
				ToolResultMsg{Name: "bash", Result: "out " + bad},
			}
		}},
		{"permission prompt", func() []any {
			return []any{AskUserMsg{AskID: "a", Prompt: permissions.FormatPrompt("bash", map[string]any{"command": "ls" + bad})}}
		}},
		{"question", func() []any { return []any{AskUserMsg{AskID: "q", Prompt: "Which? " + bad}} }},
		{"retry notice", func() []any { return []any{RetryingMsg{Attempt: 1, Message: "slow " + bad}} }},
		{"turn error", func() []any { return []any{StreamDoneMsg{Err: errString("boom " + bad)}} }},
		{"history", func() []any {
			return []any{historyBatchMsg{sessionID: "s1", lines: historyLines([]domain.TranscriptMessage{
				{Role: "user", Content: "q " + bad},
				{Role: "assistant", Content: "a " + bad},
			}, 80)}}
		}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			m := newTestModel(t)
			m.Session = &domain.Session{ID: "s1"}
			m.turnActive = true
			next, _ := m.Update(windowSize(100, 40))
			m = next.(Model)
			for _, msg := range tc.msgs() {
				m = applyMsg(t, m, msg)
			}
			frame := m.View()
			for _, h := range hostile {
				if strings.Contains(frame, h) {
					t.Errorf("frame contains %q", h)
				}
			}
			if strings.Contains(frame, "javascript:") && strings.Contains(frame, "\x1b]8;;javascript") {
				t.Error("frame links to a javascript: URL")
			}
		})
	}
}

type errString string

func (e errString) Error() string { return string(e) }

func windowSize(w, h int) tea.WindowSizeMsg { return tea.WindowSizeMsg{Width: w, Height: h} }

// applyMsg updates m with msg and applies the transcript output its
// commands produce right away. Commands that wait (ticks, network) are
// left running and ignored.
func applyMsg(t *testing.T, m Model, msg tea.Msg) Model {
	t.Helper()
	next, cmd := m.Update(msg)
	m = next.(Model)
	for _, out := range quickMsgs(cmd) {
		switch out.(type) {
		case AppendViewMsg, BatchViewMsg:
			next, _ := m.Update(out)
			m = next.(Model)
		}
	}
	return m
}

// quickMsgs runs cmd, expanding batches and sequences, and returns the
// messages that arrive within a few milliseconds.
func quickMsgs(cmd tea.Cmd) []tea.Msg {
	if cmd == nil {
		return nil
	}
	ch := make(chan tea.Msg, 1)
	go func() { ch <- cmd() }()
	var msg tea.Msg
	select {
	case msg = <-ch:
	case <-time.After(30 * time.Millisecond):
		return nil
	}
	var cmds []tea.Cmd
	switch v := msg.(type) {
	case tea.BatchMsg:
		cmds = v
	default:
		rv := reflect.ValueOf(msg)
		if rv.Kind() != reflect.Slice || rv.Type().Elem() != reflect.TypeOf(tea.Cmd(nil)) {
			return []tea.Msg{msg}
		}
		for i := 0; i < rv.Len(); i++ {
			cmds = append(cmds, rv.Index(i).Interface().(tea.Cmd))
		}
	}
	var out []tea.Msg
	for _, c := range cmds {
		out = append(out, quickMsgs(c)...)
	}
	return out
}
