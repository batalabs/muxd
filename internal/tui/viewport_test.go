// Copyright (c) 2026 muxd.sh by Bata Labs
// SPDX-License-Identifier: MIT

package tui

import (
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/x/ansi"

	"github.com/batalabs/muxd/internal/domain"
)

// TestModel_View_DoesNotMutate renders before the first WindowSizeMsg and
// after a size change Update has not seen, and checks the model's
// transcript blocks are unchanged.
func TestModel_View_DoesNotMutate(t *testing.T) {
	tests := []struct {
		name  string
		setup func(Model) Model
	}{
		{"before the first window size", func(m Model) Model { return m }},
		{"size set without an update", func(m Model) Model {
			m = applyMsg(t, m, windowSize(100, 30))
			m.width = 50
			return m
		}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			m := tc.setup(newTestModel(t))
			m.chatViewport.AppendRaw(domain.TranscriptMessage{Role: "user", Content: strings.Repeat("word ", 40)}, "rendered at 80")
			before := make([]string, len(m.chatViewport.blocks))
			for i, b := range m.chatViewport.blocks {
				before[i] = b.rendered
			}
			_ = m.View()
			for i, b := range m.chatViewport.blocks {
				if b.rendered != before[i] {
					t.Fatalf("View re-rendered block %d of the model's transcript", i)
				}
			}
		})
	}
}

// TestModel_PillHit_OnlyWhereDrawn checks that a click where the pill would
// be does nothing when the transcript is too narrow to draw it.
func TestModel_PillHit_OnlyWhereDrawn(t *testing.T) {
	m := scrolledModel(t)
	m.width = 20
	m = m.syncViewport()
	m.chatViewport.vp.ScrollUp(5)
	if strings.Contains(ansi.Strip(m.View()), "Back to bottom") {
		t.Fatal("setup: pill drawn at width 20")
	}
	l := m.layout()
	pillW := ansi.StringWidth(bottomPillText)
	for x := (l.chatWidth - pillW) / 2; x < (l.chatWidth-pillW)/2+pillW; x++ {
		if m.pillHit(x, l.viewportHeight-1) {
			t.Fatalf("click at x=%d hits a pill that is not drawn", x)
		}
	}
}

// TestModel_ClearTranscript_ResetsBlockIndexes checks that /clear and /new
// forget the tool group and pipeline blocks they removed, so Ctrl+O and
// pipeline updates cannot overwrite unrelated blocks added afterwards.
func TestModel_ClearTranscript_ResetsBlockIndexes(t *testing.T) {
	for _, command := range []string{"/clear", "/new"} {
		t.Run(command, func(t *testing.T) {
			m := newTestModel(t)
			m.Session = &domain.Session{ID: "s1"}
			m = applyMsg(t, m, windowSize(100, 30))
			m = applyMsg(t, m, ToolStatusMsg{Name: "file_read", Input: map[string]any{"path": "a.go"}})
			m = applyMsg(t, m, ToolResultMsg{Name: "file_read", Result: "package a"})
			m.pipelineActive, m.pipelineBlockIdx = true, m.chatViewport.BlockCount()-1
			if command == "/clear" {
				next, _ := m.handleSlashCommand(command)
				m = next.(Model)
			} else {
				next, _ := m.handleSessionStarted(sessionStartedMsg{fromID: "s1", session: &domain.Session{ID: "s2"}})
				m = next.(Model)
			}
			for i := 0; i < 4; i++ {
				m.chatViewport.Append("notice " + string(rune('a'+i)))
			}
			before := m.chatViewport.vp.View()
			next, _ := m.handleKey(tea.KeyMsg{Type: tea.KeyCtrlO})
			m = next.(Model)
			if got := m.chatViewport.vp.View(); got != before {
				t.Error("Ctrl+O changed blocks added after the transcript was cleared")
			}
			if m.pipelineActive {
				t.Error("pipeline still tracks a block that was cleared")
			}
			if len(m.filePathToBlockIdx) != 0 {
				t.Errorf("file index still points at cleared blocks: %v", m.filePathToBlockIdx)
			}
		})
	}
}
