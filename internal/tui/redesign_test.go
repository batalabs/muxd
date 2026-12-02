// Copyright (c) 2026 muxd.sh by Bata Labs
// SPDX-License-Identifier: MIT

package tui

import (
	"strings"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
	"github.com/charmbracelet/x/ansi"
	"github.com/muesli/termenv"

	"github.com/batalabs/muxd/internal/domain"
)

// assertFits fails when any line of out is wider than width cells.
func assertFits(t *testing.T, out string, width int) {
	t.Helper()
	for _, line := range strings.Split(out, "\n") {
		if w := ansi.StringWidth(line); w > width {
			t.Errorf("line is %d cells, wider than %d: %q", w, width, ansi.Strip(line))
		}
	}
}

func TestRenderWelcomeCard(t *testing.T) {
	card := welcomeCard{version: "0.9.1", cwd: "~/code/project", model: "sonnet", worker: "this machine", perms: "full-auto"}
	for _, width := range []int{120, 80, 60, 40, 24} {
		raw := renderWelcomeCard(card, width)
		got := ansi.Strip(raw)
		assertFits(t, raw, width)
		if strings.Contains(got, "╭") {
			t.Errorf("width %d: the startup header has no frame:\n%s", width, got)
		}
		for _, want := range []string{"✻ muxd", "~/code/project", "/model", "/help"} {
			if !strings.Contains(got, want) {
				t.Errorf("width %d: missing %q in:\n%s", width, want, got)
			}
		}
		if width >= 80 {
			for _, want := range []string{"(v0.9.1)", "model: sonnet", "permissions: full-auto", "To get started", "choose another model"} {
				if !strings.Contains(got, want) {
					t.Errorf("width %d: missing %q in:\n%s", width, want, got)
				}
			}
		}
	}
}

func TestOverlayStartupMark(t *testing.T) {
	content := "header\n" + strings.Repeat("\n", 20)
	got := ansi.Strip(overlayStartupMark(content, 80))
	if !strings.Contains(got, strings.TrimSpace(startupMark[1])) {
		t.Errorf("mark not drawn:\n%s", got)
	}
	if lineCount(got) != lineCount(content) {
		t.Errorf("overlay changed the height")
	}
	small := "header\n\n\n"
	if overlayStartupMark(small, 80) != small {
		t.Error("mark should be skipped without room")
	}
	m := Model{Session: &domain.Session{ID: "s"}}
	if m.showStartupMark() {
		t.Error("without colour the mark cannot be dimmed and should be hidden")
	}
	old := lipgloss.ColorProfile()
	t.Cleanup(func() { lipgloss.SetColorProfile(old) })
	lipgloss.SetColorProfile(termenv.TrueColor)
	if !m.showStartupMark() {
		t.Error("mark should show before the first message")
	}
	m.messages = []domain.TranscriptMessage{{Role: "user", Content: "hi"}}
	if m.showStartupMark() {
		t.Error("mark should go after the first message")
	}
}

func TestReflowBlock_WelcomeCardFollowsWidth(t *testing.T) {
	card := welcomeCard{version: "1.0", cwd: strings.Repeat("d", 70)}
	if got := reflowBlock(card, 50); ansi.StringWidth(strings.Split(got, "\n")[0]) > 50 {
		t.Errorf("card not re-rendered at the new width:\n%s", ansi.Strip(got))
	}
}

func TestModel_RenderInputBox(t *testing.T) {
	tests := []struct {
		name    string
		model   Model
		want    []string
		notWant []string
		rows    int
	}{
		{"before the first message shows a starter hint", Model{width: 80}, []string{"›▕" + starterHint}, []string{"Ask muxd"}, 3},
		{"after a turn the empty prompt is quiet", Model{width: 80, history: []string{"x"}}, []string{"›▕"}, []string{starterHint}, 3},
		{"a suggestion shows as ghost text", Model{width: 80, history: []string{"x"}, suggestion: "Run the tests"}, []string{"Run the tests", "tab to accept"}, nil, 3},
		{"typed text replaces the hint", Model{width: 80, input: "fix it", inputCursor: 6}, []string{"› fix it"}, nil, 3},
		{"pending question asks for an answer", Model{width: 80, pendingAsk: true}, []string{"Type your answer"}, nil, 3},
		{"running turn offers to queue", Model{width: 80, turnActive: true, suggestion: "hidden"}, []string{"queue a follow-up"}, []string{"hidden"}, 3},
		{"long text grows the prompt", Model{width: 40, input: strings.Repeat("word ", 30), inputCursor: 150}, []string{"› word"}, nil, 6},
		{"pasted lines grow the prompt", Model{width: 80, input: "a\nb\nc", inputCursor: 5}, []string{"› a", "  b", "  c"}, nil, 5},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			raw := tc.model.renderInputBox()
			got := ansi.Strip(raw)
			assertFits(t, raw, max(tc.model.width, 24))
			for _, w := range tc.want {
				if !strings.Contains(got, w) {
					t.Errorf("missing %q in:\n%s", w, got)
				}
			}
			for _, w := range tc.notWant {
				if strings.Contains(got, w) {
					t.Errorf("unexpected %q in:\n%s", w, got)
				}
			}
			if n := lineCount(got); n < tc.rows {
				t.Errorf("prompt has %d rows, want at least %d:\n%s", n, tc.rows, got)
			}
			if strings.ContainsAny(got, "╭╰│") {
				t.Errorf("prompt should be borderless:\n%s", got)
			}
		})
	}
}

func TestModel_RenderInput_FitsNarrowWidths(t *testing.T) {
	for _, w := range []int{40, 60, 100} {
		m := Model{width: w, modelLabel: "some-model", input: "/he", inputCursor: 3}
		assertFits(t, m.renderInput(), w)
		m.input, m.showShortcuts = "", true
		assertFits(t, m.renderInput(), w)
	}
}

func TestModel_ShortcutsPanel(t *testing.T) {
	m := Model{width: 100}
	next, _ := m.handleKey(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("?")})
	m = next.(Model)
	if !m.showShortcuts {
		t.Fatal("? on an empty prompt did not open the shortcuts panel")
	}
	if m.input != "" || len(m.inputBuf) != 0 {
		t.Fatalf("? was typed into the prompt: %q", m.input)
	}
	got := ansi.Strip(m.renderInput())
	for _, want := range []string{"Ctrl+R", "past sessions", "/ commands", "@ mention a file"} {
		if !strings.Contains(got, want) {
			t.Errorf("panel missing %q:\n%s", want, got)
		}
	}
	if strings.Contains(got, "? for shortcuts") {
		t.Error("panel should replace the hint row")
	}

	t.Run("esc closes it", func(t *testing.T) {
		next, _ := m.handleKey(tea.KeyMsg{Type: tea.KeyEsc})
		if next.(Model).showShortcuts {
			t.Error("Esc left the panel open")
		}
	})
	t.Run("typing closes it and keeps the key", func(t *testing.T) {
		next, _ := m.handleKey(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("h")})
		nm := next.(Model)
		if nm.showShortcuts || string(nm.inputBuf) != "h" {
			t.Errorf("open=%v buf=%q", nm.showShortcuts, nm.inputBuf)
		}
	})
	t.Run("? with text is typed normally", func(t *testing.T) {
		m := Model{width: 100, input: "why", inputCursor: 3}
		next, _ := m.handleKey(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("?")})
		nm := next.(Model)
		if nm.showShortcuts || string(nm.inputBuf) != "?" {
			t.Errorf("open=%v buf=%q", nm.showShortcuts, nm.inputBuf)
		}
	})
}

func TestModel_SlashSuggestions(t *testing.T) {
	m := Model{width: 100, input: "/hel", inputCursor: 4}
	got := ansi.Strip(m.renderInput())
	if !strings.Contains(got, "/help") {
		t.Fatalf("typing a slash command should list matches:\n%s", got)
	}
	if !strings.Contains(got, completionDescription("/help")) {
		t.Errorf("list should show descriptions:\n%s", got)
	}

	t.Run("down arrow selects the next match", func(t *testing.T) {
		m := Model{width: 100, input: "/re", inputCursor: 3}
		items := m.liveSlashSuggestions()
		next, _ := m.handleKey(tea.KeyMsg{Type: tea.KeyDown})
		nm := next.(Model)
		if !nm.completionOn || nm.completionIdx != 1 || nm.input != items[1] {
			t.Errorf("on=%v idx=%d input=%q, want %q", nm.completionOn, nm.completionIdx, nm.input, items[1])
		}
	})
	t.Run("enter on a partial name picks the first match", func(t *testing.T) {
		m := Model{width: 100, input: "/hel", inputCursor: 4}
		m.acceptLiveSlash()
		if m.input != "/help" || !m.completionOn {
			t.Errorf("input=%q on=%v", m.input, m.completionOn)
		}
	})
	t.Run("an exact command is left alone", func(t *testing.T) {
		m := Model{width: 100, input: "/help", inputCursor: 5}
		m.acceptLiveSlash()
		if m.completionOn {
			t.Error("exact command should submit as typed")
		}
	})
	t.Run("no list after a space or while running", func(t *testing.T) {
		for _, m := range []Model{{input: "/help x"}, {input: "/he", turnActive: true}} {
			if s := m.liveSlashSuggestions(); len(s) != 0 {
				t.Errorf("%+v: unexpected suggestions %v", m.input, s)
			}
		}
	})
}

func TestRenderUserEcho(t *testing.T) {
	trim := func(s string) string {
		lines := strings.Split(ansi.Strip(s), "\n")
		for i := range lines {
			lines[i] = strings.TrimRight(lines[i], " ")
		}
		return strings.Join(lines, "\n")
	}
	raw := renderUserEcho("first line\nsecond line", 80)
	if got := trim(raw); got != "\n› first line\n  second line\n" {
		t.Errorf("got %q", got)
	}
	for _, line := range strings.Split(raw, "\n") {
		if w := ansi.StringWidth(line); w != 80 {
			t.Errorf("shaded rows should fill the width, got %d", w)
		}
	}
	msg := trim(FormatMessageForScrollback(domain.TranscriptMessage{Role: "user", Content: "hi"}, 80))
	if msg != "\n› hi\n" {
		t.Errorf("user message = %q", msg)
	}
}

func TestRenderThinking(t *testing.T) {
	long := strings.Repeat("reasoning words go here ", 40)
	got := ansi.Strip(renderThinking(long, 60, true))
	lines := strings.Split(got, "\n")
	if lines[0] != "✻ Thinking…" {
		t.Errorf("first line = %q", lines[0])
	}
	if len(lines) != 1+thinkingPreviewLines+1 || !strings.Contains(lines[len(lines)-1], "… +") {
		t.Errorf("reasoning should collapse to a preview:\n%s", got)
	}
	if later := ansi.Strip(renderThinking("short", 60, false)); strings.Contains(later, "Thinking") {
		t.Errorf("only the first chunk is labeled: %q", later)
	}
}

func TestModel_RenderWorking(t *testing.T) {
	m := Model{width: 100, turnActive: true, turnStartTime: time.Now().Add(-12 * time.Second), streaming: true, streamBuf: strings.Repeat("x", 4000)}
	got := ansi.Strip(m.renderWorking(m.width))
	for _, want := range []string{"12s", "↓ 1.0k tokens", "esc to interrupt", "…"} {
		if !strings.Contains(got, want) {
			t.Errorf("missing %q in %q", want, got)
		}
	}
	assertFits(t, m.renderWorking(40), 40)
	m.toolStatus = "Rate limited, retrying in 5s"
	if got := ansi.Strip(m.renderWorking(100)); !strings.Contains(got, "Rate limited") {
		t.Errorf("retry notice not shown: %q", got)
	}
}

func TestWorkGerund_Rotates(t *testing.T) {
	start := time.Unix(1000, 0)
	a, b := workGerund(start, start), workGerund(start, start.Add(gerundPeriod))
	if a == b || !strings.HasSuffix(a, "…") {
		t.Errorf("gerunds %q then %q", a, b)
	}
}

func TestModel_RunningTools(t *testing.T) {
	m := Model{width: 80, turnActive: true}
	m.startTool("bash", map[string]any{"command": "go test ./..."})
	m.startTool("file_read", map[string]any{"path": "a.go"})
	got := ansi.Strip(m.renderLive())
	for _, want := range []string{"Bash(go test ./...)", "Read(a.go)"} {
		if !strings.Contains(got, want) {
			t.Errorf("missing %q in:\n%s", want, got)
		}
	}
	if in := m.finishTool("file_read"); in["path"] != "a.go" {
		t.Errorf("finishTool returned %v", in)
	}
	if len(m.runningTools) != 1 || m.runningTools[0].name != "bash" {
		t.Errorf("running tools = %+v", m.runningTools)
	}
	if m.finishTool("grep") != nil {
		t.Error("unknown tool should return nil input")
	}
}

func TestModel_HandleToolResult_DrawsTheCall(t *testing.T) {
	m := Model{width: 80}
	m.chatViewport.Init(80, 20)
	next, _ := m.handleToolStatus(ToolStatusMsg{Name: "file_read", Input: map[string]any{"path": "go.mod"}})
	next, _ = next.(Model).handleToolResult(ToolResultMsg{Name: "file_read", Result: "module x"})
	nm := next.(Model)
	got := ansi.Strip(nm.chatViewport.blocks[nm.chatViewport.BlockCount()-1].rendered)
	if !strings.Contains(got, "• Explored\n  └ Read go.mod") {
		t.Errorf("transcript = %q", got)
	}
	if len(nm.runningTools) != 0 {
		t.Error("finished tool still listed as running")
	}
}

func TestHistoryLines_PairsToolCallsWithResults(t *testing.T) {
	msgs := []domain.TranscriptMessage{
		{Role: "user", Content: "read it"},
		{Role: "assistant", Blocks: []domain.ContentBlock{
			{Type: "text", Text: "Reading."},
			{Type: "tool_use", ToolUseID: "t1", ToolName: "file_read", ToolInput: map[string]any{"path": "a.go"}},
		}},
		{Role: "user", Blocks: []domain.ContentBlock{{Type: "tool_result", ToolUseID: "t1", ToolName: "file_read", ToolResult: "x\ny"}}},
		{Role: "assistant", Content: "Done."},
	}
	got := ansi.Strip(strings.Join(historyLines(msgs, 80), "\n\n"))
	for _, want := range []string{"› read it", "• Reading.", "• Explored\n  └ Read a.go", "• Done."} {
		if !strings.Contains(got, want) {
			t.Errorf("missing %q in:\n%s", want, got)
		}
	}
	if strings.Count(got, "Read a.go") != 1 {
		t.Errorf("tool result should appear once:\n%s", got)
	}
}
