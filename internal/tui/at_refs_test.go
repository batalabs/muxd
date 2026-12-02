// Copyright (c) 2026 muxd.sh by Bata Labs
// SPDX-License-Identifier: MIT

package tui

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/batalabs/muxd/internal/domain"
)

// inDir runs the test with the working directory set to a temp project.
func inDir(t *testing.T, files map[string]string) string {
	t.Helper()
	dir := t.TempDir()
	for name, body := range files {
		p := filepath.Join(dir, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	old, _ := os.Getwd()
	if err := os.Chdir(dir); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chdir(old) })
	return dir
}

func TestUnwrapMediaRefs(t *testing.T) {
	tests := []struct{ in, want string }{
		{"look at @logo.png please", "look at logo.png please"},
		{"read @notes.pdf", "read notes.pdf"},
		{"explain @main.go", "explain @main.go"},
		{"mail me@example.com", "mail me@example.com"},
	}
	for _, tc := range tests {
		if got := unwrapMediaRefs(tc.in); got != tc.want {
			t.Errorf("unwrapMediaRefs(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
}

func TestEchoMessage_ShowsWhatWasTyped(t *testing.T) {
	sent := domain.TranscriptMessage{Role: "user", Content: "explain [File: main.go]\npackage main\n"}
	if got := echoMessage(sent, "explain @main.go"); got.Content != "explain @main.go" {
		t.Errorf("echo = %q", got.Content)
	}
	withImage := domain.TranscriptMessage{Role: "user", Content: "x", Blocks: []domain.ContentBlock{
		{Type: "image", ImagePath: "logo.png"}, {Type: "text", Text: "expanded"}}}
	got := echoMessage(withImage, "see @logo.png")
	if got.Blocks[0].Type != "image" || got.Blocks[1].Text != "see @logo.png" {
		t.Errorf("echo blocks = %+v", got.Blocks)
	}
}

// typeText sends each rune as a key and flushes the input buffer.
func typeText(t *testing.T, m Model, s string) Model {
	t.Helper()
	for _, r := range s {
		next, _ := m.handleKey(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{r}})
		m = next.(Model)
		next, _ = m.handleInputFlush()
		m = next.(Model)
	}
	return m
}

func TestModel_AtMentionFlow(t *testing.T) {
	inDir(t, map[string]string{"main.go": "package main\n", "makefile": "all:\n", "internal/tui/view.go": "package tui\n"})
	tests := []struct {
		name  string
		typed string
		keys  []tea.KeyType
		want  string
		open  bool
	}{
		{"typing @ lists files", "fix @ma", nil, "fix @ma", true},
		{"tab accepts the highlighted file", "fix @ma", []tea.KeyType{tea.KeyTab}, "fix @main.go ", false},
		{"down then tab accepts the next file", "fix @ma", []tea.KeyType{tea.KeyDown, tea.KeyTab}, "fix @makefile ", false},
		{"up only moves the highlight", "fix @ma", []tea.KeyType{tea.KeyUp}, "fix @ma", true},
		{"navigating up and down never writes into the prompt", "fix @", []tea.KeyType{tea.KeyUp, tea.KeyUp, tea.KeyDown, tea.KeyUp, tea.KeyUp}, "fix @", true},
		{"up then tab accepts the item above", "fix @ma", []tea.KeyType{tea.KeyUp, tea.KeyTab}, "fix @makefile ", false},
		{"a folder stays open", "@inter", []tea.KeyType{tea.KeyTab}, "@internal/", true},
		{"nested paths complete", "@internal/t", []tea.KeyType{tea.KeyTab}, "@internal/tui/", true},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			m := typeText(t, Model{width: 80}, tc.typed)
			for _, k := range tc.keys {
				next, _ := m.handleKey(tea.KeyMsg{Type: k})
				m = next.(Model)
			}
			if m.input != tc.want || (m.completionOn && m.completionAt) != tc.open {
				t.Errorf("input=%q open=%v completions=%v, want %q open=%v", m.input, m.completionOn, m.completions, tc.want, tc.open)
			}
		})
	}
}

func TestModel_AtMentionEnterAcceptsWithoutSending(t *testing.T) {
	inDir(t, map[string]string{"main.go": "package main\n"})
	m := typeText(t, Model{width: 80}, "explain @mai")
	next, _ := m.handleEnterConfirmed()
	m = next.(Model)
	if m.input != "explain @main.go " || m.turnActive {
		t.Errorf("input=%q active=%v", m.input, m.turnActive)
	}
	if !strings.Contains(ExpandAtReferences(m.input, ""), "package main") {
		t.Error("the accepted reference should expand to the file contents")
	}
}
