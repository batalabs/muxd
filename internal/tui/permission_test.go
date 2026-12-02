// Copyright (c) 2026 muxd.sh by Bata Labs
// SPDX-License-Identifier: MIT

package tui

import (
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/x/ansi"

	"github.com/batalabs/muxd/internal/domain"
	"github.com/batalabs/muxd/internal/permissions"
)

func TestParsePermissionPrompt(t *testing.T) {
	tests := []struct {
		name    string
		prompt  string
		ok      bool
		tool    string
		title   string
		choices int
	}{
		{"bash", permissions.FormatPrompt("bash", map[string]any{"command": "rm -rf build"}), true, "bash", "Run command?", 2},
		{"edit", permissions.FormatPrompt("file_edit", map[string]any{"path": "a.go", "old_string": "x"}), true, "file_edit", "Edit file?", 3},
		{"write", permissions.FormatPrompt("file_write", map[string]any{"path": "a.go"}), true, "file_write", "Write file?", 3},
		{"other tool", permissions.FormatPrompt("http_request", map[string]any{"path": "/x"}), true, "http_request", "Allow HTTP?", 2},
		{"plain question", "Which database should I use?", false, "", "", 0},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			req, ok := parsePermissionPrompt(tc.prompt)
			if ok != tc.ok {
				t.Fatalf("ok = %v, want %v", ok, tc.ok)
			}
			if !ok {
				return
			}
			if req.tool != tc.tool || req.title() != tc.title || len(req.choices()) != tc.choices {
				t.Errorf("tool=%q title=%q choices=%d", req.tool, req.title(), len(req.choices()))
			}
			if last := req.choices()[len(req.choices())-1]; last.answer != "deny" {
				t.Errorf("last choice must be no, got %+v", last)
			}
		})
	}
}

func TestRenderPermissionDialog(t *testing.T) {
	req, _ := parsePermissionPrompt(permissions.FormatPrompt("bash", map[string]any{"command": "go test ./..."}))
	for _, w := range []int{40, 80, 120} {
		raw := renderPermissionDialog(req, 1, w)
		got := ansi.Strip(raw)
		assertFits(t, raw, w)
		for _, want := range []string{"Run command?", "go test ./...", "1. Yes", "❯ 2. No", "esc for no"} {
			if !strings.Contains(got, want) {
				t.Errorf("width %d: missing %q in:\n%s", w, want, got)
			}
		}
	}
	edit, _ := parsePermissionPrompt(permissions.FormatPrompt("file_edit", map[string]any{"path": "main.go", "old_string": "old line"}))
	got := ansi.Strip(renderPermissionDialog(edit, 0, 80))
	for _, want := range []string{"Edit file?", "main.go", "- old line", "don't ask again for edits in this session"} {
		if !strings.Contains(got, want) {
			t.Errorf("missing %q in:\n%s", want, got)
		}
	}
}

// permModel is a model waiting on a tool approval.
func permModel(tool string) Model {
	m := Model{width: 80, Session: &domain.Session{ID: "s1"}}
	next, _ := m.handleAskUser(AskUserMsg{AskID: "a1", Prompt: permissions.FormatPrompt(tool, map[string]any{"command": "ls", "path": "a.go"})})
	return next.(Model)
}

func TestModel_PermissionKeys(t *testing.T) {
	key := func(k tea.KeyType, r ...rune) tea.KeyMsg { return tea.KeyMsg{Type: k, Runes: r} }
	tests := []struct {
		name       string
		tool       string
		keys       []tea.KeyMsg
		answered   bool
		choice     int
		acceptEdit bool
	}{
		{"down moves the highlight", "file_edit", []tea.KeyMsg{key(tea.KeyDown)}, false, 1, false},
		{"up wraps to the last choice", "bash", []tea.KeyMsg{key(tea.KeyUp)}, false, 1, false},
		{"enter confirms the highlighted choice", "bash", []tea.KeyMsg{key(tea.KeyEnter)}, true, 0, false},
		{"a digit answers directly", "bash", []tea.KeyMsg{key(tea.KeyRunes, '2')}, true, 0, false},
		{"out-of-range digits are ignored", "bash", []tea.KeyMsg{key(tea.KeyRunes, '7')}, false, 0, false},
		{"esc answers no", "bash", []tea.KeyMsg{key(tea.KeyEsc)}, true, 0, false},
		{"don't ask again keeps the saved mode", "file_edit", []tea.KeyMsg{key(tea.KeyRunes, '2')}, true, 0, true},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			m := permModel(tc.tool)
			if _, ok := m.permission(); !ok {
				t.Fatal("permission prompt not recognized")
			}
			var cur tea.Model = m
			for _, k := range tc.keys {
				cur, _ = cur.(Model).handleKey(k)
			}
			got := cur.(Model)
			if answered := !got.pendingAsk; answered != tc.answered {
				t.Fatalf("answered = %v, want %v", answered, tc.answered)
			}
			if !tc.answered && got.permChoice != tc.choice {
				t.Errorf("choice = %d, want %d", got.permChoice, tc.choice)
			}
			if tc.answered && !got.turnActive {
				t.Error("answering should resume the turn")
			}
			if tc.acceptEdit && got.Prefs.PermissionsMode != "" {
				t.Errorf("saved mode = %q, want it unchanged", got.Prefs.PermissionsMode)
			}
		})
	}
}

func TestModel_PermissionReplacesInput(t *testing.T) {
	m := permModel("bash")
	got := ansi.Strip(m.renderBottom())
	if !strings.Contains(got, "Run command?") || strings.Contains(got, "? for shortcuts") {
		t.Errorf("bottom area:\n%s", got)
	}
}

func TestModel_QuestionBox(t *testing.T) {
	m := Model{width: 80, Session: &domain.Session{ID: "s1"}}
	next, cmd := m.handleAskUser(AskUserMsg{AskID: "q", Prompt: "Which port should the server use?"})
	if cmd != nil {
		t.Error("the question is shown live, not printed")
	}
	m = next.(Model)
	got := ansi.Strip(m.renderBottom())
	for _, want := range []string{"muxd has a question", "Which port", "Type your answer"} {
		if !strings.Contains(got, want) {
			t.Errorf("missing %q in:\n%s", want, got)
		}
	}
	m.input = "8080"
	next, cmd = m.handleEnterConfirmed()
	if next.(Model).pendingAsk {
		t.Fatal("answer not sent")
	}
	echo := ansi.Strip(scrollbackText(t, cmd))
	if !strings.Contains(echo, "Which port") || !strings.Contains(echo, "› 8080") {
		t.Errorf("transcript echo = %q", echo)
	}
}
