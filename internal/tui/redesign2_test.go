// Copyright (c) 2026 muxd.sh by Bata Labs
// SPDX-License-Identifier: MIT

package tui

import (
	"errors"
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/x/ansi"

	"github.com/batalabs/muxd/internal/config"
	"github.com/batalabs/muxd/internal/daemon"
	"github.com/batalabs/muxd/internal/domain"
)

func TestWrapInline(t *testing.T) {
	tests := []struct {
		name  string
		in    string
		width int
		want  []string
	}{
		{"bold survives a wrap", "aa **bold words that wrap** bb", 12, []string{"aa bold", "words that", "wrap bb"}},
		{"code span keeps its text", "run `go test ./...` now", 40, []string{"run go test ./... now"}},
		{"link falls back to text and url without colour", "see [docs](https://x.dev) now", 60, []string{"see docs (https://x.dev) now"}},
		{"bare url", "go to https://x.dev.", 60, []string{"go to https://x.dev."}},
		{"italic and strike", "*soft* and ~~gone~~", 60, []string{"soft and gone"}},
		{"stray stars stay literal", "a * b * c", 60, []string{"a * b * c"}},
		{"long words are split", strings.Repeat("x", 25), 10, []string{"xxxxxxxxxx", "xxxxxxxxxx", "xxxxx"}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			lines := wrapInline(tc.in, tc.width)
			var got []string
			for _, l := range lines {
				got = append(got, ansi.Strip(l))
				if w := ansi.StringWidth(l); w > tc.width {
					t.Errorf("line %q is %d cells", ansi.Strip(l), w)
				}
			}
			if strings.Join(got, "|") != strings.Join(tc.want, "|") {
				t.Errorf("got %q, want %q", got, tc.want)
			}
		})
	}
}

func TestParseInline_StylesAndLinks(t *testing.T) {
	spans := parseInline("a **b *c* d** [l](https://u) `k`")
	var bold, boldItalic, link, code bool
	for _, sp := range spans {
		bold = bold || (sp.text == "b " && sp.st == stBold)
		boldItalic = boldItalic || (sp.text == "c" && sp.st == stBold|stItalic)
		code = code || (sp.text == "k" && sp.st == stCode)
		link = link || strings.Contains(sp.text, "l (https://u)")
	}
	if !bold || !boldItalic || !code || !link {
		t.Errorf("spans = %+v", spans)
	}
	old := hyperlinksEnabled
	hyperlinksEnabled = func() bool { return true }
	t.Cleanup(func() { hyperlinksEnabled = old })
	out := ApplyInlineFormatting("[docs](https://x.dev)")
	if !strings.Contains(out, "\x1b]8;;https://x.dev") || ansi.Strip(out) != "docs" {
		t.Errorf("expected an OSC 8 hyperlink, got %q", out)
	}
}

func TestRenderAssistantLines_RichBlocks(t *testing.T) {
	in := "- [ ] todo\n- [x] done\n- top\n  - nested\n    - deeper\n\n> quoted **text**\n\n### small heading"
	got := make([]string, 0)
	for _, l := range RenderAssistantLines(in, 60) {
		got = append(got, ansi.Strip(l))
	}
	joined := strings.Join(got, "\n")
	for _, want := range []string{"☐ todo", "☒ done", "• top", "  ◦ nested", "    ‣ deeper", "> quoted text", "small heading"} {
		if !strings.Contains(joined, want) {
			t.Errorf("missing %q in:\n%s", want, joined)
		}
	}
}

func TestModel_ToolGroups(t *testing.T) {
	read := func(p string) toolCall {
		return toolCall{name: "file_read", input: map[string]any{"path": p}, result: "x"}
	}
	m := Model{width: 80}
	m.chatViewport.Init(80, 20)
	m = m.addToolCall(read("a.go"))
	m = m.addToolCall(read("b.go"))
	if m.chatViewport.BlockCount() != 1 || len(m.curGroup.calls) != 2 {
		t.Fatalf("consecutive reads should share a block: blocks=%d calls=%d", m.chatViewport.BlockCount(), len(m.curGroup.calls))
	}
	last := func(m Model) string { return ansi.Strip(m.chatViewport.blocks[m.chatViewport.BlockCount()-1].rendered) }
	if !strings.Contains(last(m), "Read a.go, b.go") {
		t.Errorf("block = %q", last(m))
	}
	m = m.addToolCall(toolCall{name: "bash", input: map[string]any{"command": "ls"}, result: "a"})
	if m.chatViewport.BlockCount() != 2 || !strings.HasPrefix(last(m), "• Ran") {
		t.Errorf("a command should start a new group: %q", last(m))
	}
	m.chatViewport.Append("some reply text")
	m = m.addToolCall(toolCall{name: "bash", input: map[string]any{"command": "pwd"}, result: "/"})
	if m.chatViewport.BlockCount() != 4 {
		t.Errorf("text between calls should end the group, blocks=%d", m.chatViewport.BlockCount())
	}

	t.Run("ctrl+o toggles the newest group", func(t *testing.T) {
		next, _ := m.handleKey(tea.KeyMsg{Type: tea.KeyCtrlO})
		nm := next.(Model)
		if !nm.curGroup.expanded || !strings.Contains(last(nm), "Hide details") {
			t.Errorf("not expanded: %q", last(nm))
		}
		next, _ = nm.handleKey(tea.KeyMsg{Type: tea.KeyCtrlO})
		if next.(Model).curGroup.expanded {
			t.Error("second ctrl+o should collapse")
		}
	})
	t.Run("a new turn starts a new group", func(t *testing.T) {
		if m.endToolGroup().groupBlock != 0 {
			t.Error("endToolGroup kept the group")
		}
	})
	t.Run("resize re-renders the group", func(t *testing.T) {
		if got := reflowBlock(m.curGroup, 40); !strings.Contains(ansi.Strip(got), "• Ran") {
			t.Errorf("reflow = %q", got)
		}
	})
}

func TestToolBullet(t *testing.T) {
	if got := ansi.Strip(toolBullet(toolDone, 0)); got != glyphDot {
		t.Errorf("done marker = %q", got)
	}
	if a, b := toolBullet(toolRunning, 0), toolBullet(toolRunning, 1); ansi.Strip(a) == ansi.Strip(b) {
		t.Error("running marker should animate")
	}
	if got := ansi.Strip(toolBullet(toolFailed, 0)); got != glyphDot {
		t.Errorf("failed marker = %q", got)
	}
}

func TestModel_Suggestions(t *testing.T) {
	old := suggestFetcher
	t.Cleanup(func() { suggestFetcher = old })
	suggestFetcher = func(Model, string) (string, error) { return "Run the tests", nil }
	base := Model{width: 80, Daemon: daemon.NewDaemonClient(0), Session: &domain.Session{ID: "s"}, history: []string{"x"}}

	m, cmd := base.requestSuggestion()
	if cmd == nil {
		t.Fatal("expected a suggestion request")
	}
	next, _ := m.Update(cmd())
	m = next.(Model)
	if !m.suggestionVisible() || m.suggestion != "Run the tests" {
		t.Fatalf("suggestion = %q visible=%v", m.suggestion, m.suggestionVisible())
	}

	t.Run("tab accepts it", func(t *testing.T) {
		next, _ := m.handleKey(tea.KeyMsg{Type: tea.KeyTab})
		nm := next.(Model)
		if nm.input != "Run the tests" || nm.suggestion != "" {
			t.Errorf("input=%q suggestion=%q", nm.input, nm.suggestion)
		}
	})
	t.Run("esc dismisses it", func(t *testing.T) {
		next, _ := m.handleKey(tea.KeyMsg{Type: tea.KeyEsc})
		if next.(Model).suggestionVisible() {
			t.Error("still visible")
		}
	})
	t.Run("typing replaces it", func(t *testing.T) {
		next, _ := m.handleKey(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("f")})
		nm := next.(Model)
		if nm.suggestion != "" || string(nm.inputBuf) != "f" {
			t.Errorf("suggestion=%q buf=%q", nm.suggestion, nm.inputBuf)
		}
	})
	t.Run("a stale answer is ignored", func(t *testing.T) {
		nm, _ := base.requestSuggestion()
		next, _ := nm.handleSuggestion(suggestionMsg{gen: nm.suggestGen - 1, text: "old"})
		if next.(Model).suggestion != "" {
			t.Error("stale suggestion shown")
		}
		busy := nm
		busy.turnActive = true
		next, _ = busy.handleSuggestion(suggestionMsg{gen: busy.suggestGen, text: "late"})
		if next.(Model).suggestion != "" {
			t.Error("suggestion shown during a turn")
		}
	})
	t.Run("turned off by the preference", func(t *testing.T) {
		off := base
		off.Prefs = config.Preferences{HideSuggestions: true}
		if _, cmd := off.requestSuggestion(); cmd != nil {
			t.Error("no request expected when suggestions are off")
		}
	})
	t.Run("errors show nothing", func(t *testing.T) {
		suggestFetcher = func(Model, string) (string, error) { return "", errors.New("down") }
		_, cmd := base.requestSuggestion()
		if msg := cmd(); msg != nil {
			t.Errorf("got %#v", msg)
		}
	})
}

func TestModel_SlashTabCompletes(t *testing.T) {
	tests := []struct {
		name  string
		model Model
		keys  []tea.KeyType
		want  string
	}{
		{"tab completes the first match with a space", Model{width: 80, input: "/hel", inputCursor: 4}, []tea.KeyType{tea.KeyTab}, "/help "},
		{"tab completes the highlighted match", Model{width: 80, input: "/re", inputCursor: 3}, []tea.KeyType{tea.KeyDown, tea.KeyTab}, ""},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			items := tc.model.liveSlashSuggestions()
			var cur tea.Model = tc.model
			for _, k := range tc.keys {
				cur, _ = cur.(Model).handleKey(tea.KeyMsg{Type: k})
			}
			got := cur.(Model)
			want := tc.want
			if want == "" {
				want = items[1] + " "
			}
			if got.input != want || got.completionOn || got.turnActive {
				t.Errorf("input=%q on=%v active=%v, want %q", got.input, got.completionOn, got.turnActive, want)
			}
		})
	}
}

func TestModel_Warnings(t *testing.T) {
	m := Model{width: 80}
	next, cmd := m.handleRetrying(RetryingMsg{Attempt: 2, WaitMs: 3000, Message: "Rate limited"})
	got := ansi.Strip(scrollbackText(t, cmd))
	if !strings.Contains(got, "⚠ Rate limited — retrying in 3s (attempt 2)") {
		t.Errorf("warning = %q", got)
	}
	m = next.(Model)
	if m.warnings != 1 || !strings.Contains(ansi.Strip(m.renderStatusRow()), "⚠ 1") {
		t.Errorf("warnings=%d status=%q", m.warnings, ansi.Strip(m.renderStatusRow()))
	}
	m.lastInputTokens = 120_000
	m, cmd = m.checkContextWarning()
	if !strings.Contains(ansi.Strip(scrollbackText(t, cmd)), "Context is 93% full") {
		t.Error("expected a context warning")
	}
	if _, again := m.checkContextWarning(); again != nil {
		t.Error("the context warning should show once")
	}
	m.lastInputTokens = 1000
	if m, _ = m.checkContextWarning(); m.contextWarned {
		t.Error("room again should re-arm the warning")
	}
}

func TestModel_AskSendFailed(t *testing.T) {
	m := Model{width: 80, turnActive: true}
	next, cmd := m.Update(askSendFailedMsg{askID: "a1", prompt: "Which port?", err: errors.New("connection refused")})
	nm := next.(Model)
	if nm.turnActive || !nm.pendingAsk || nm.pendingAskID != "a1" || nm.askPrompt != "Which port?" {
		t.Errorf("question not reopened: %+v", nm.pendingAsk)
	}
	if got := ansi.Strip(scrollbackText(t, cmd)); !strings.Contains(got, "Could not send your answer") {
		t.Errorf("error = %q", got)
	}
}

func TestStatusRow_Chips(t *testing.T) {
	tests := []struct {
		name    string
		model   Model
		want    []string
		notWant []string
	}{
		{"emoji and model", Model{width: 120, modelLabel: "sonnet", Prefs: config.Preferences{FooterEmoji: "🚀"}}, []string{"🚀 sonnet"}, nil},
		{"title when footer.session is on", Model{width: 120, modelLabel: "m", Session: &domain.Session{Title: "Fix login"}, Prefs: config.Preferences{FooterSession: true}}, []string{"Fix login"}, nil},
		{"no title when footer.session is off", Model{width: 120, modelLabel: "m", Session: &domain.Session{Title: "Fix login"}}, nil, []string{"Fix login"}},
		{"placeholder title is hidden", Model{width: 120, modelLabel: "m", Session: &domain.Session{Title: "New Session"}, Prefs: config.Preferences{FooterSession: true}}, nil, []string{"New Session"}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := ansi.Strip(tc.model.renderStatusRow())
			for _, w := range tc.want {
				if !strings.Contains(got, w) {
					t.Errorf("missing %q in %q", w, got)
				}
			}
			for _, w := range tc.notWant {
				if strings.Contains(got, w) {
					t.Errorf("unexpected %q in %q", w, got)
				}
			}
		})
	}
	if contextStyle(80).GetForeground() == contextStyle(30).GetForeground() || contextStyle(30).GetForeground() == contextStyle(10).GetForeground() {
		t.Error("context colours should change as the window fills")
	}
}

func TestParseUnifiedDiff_TruncationNotice(t *testing.T) {
	rows := parseUnifiedDiff("@@ -1 +1 @@\n-a\n+b\n... 50 more lines (diff truncated)\n")
	last := rows[len(rows)-1]
	if last.op != '!' {
		t.Fatalf("notice parsed as %q", last.op)
	}
	out := ansi.Strip(strings.Join(renderDiffRows(rows, 60), "\n"))
	if !strings.Contains(out, "      ... 50 more lines") {
		t.Errorf("notice should have no line number:\n%s", out)
	}
}
