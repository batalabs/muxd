// Copyright (c) 2026 muxd.sh by Bata Labs
// SPDX-License-Identifier: MIT

package tui

import (
	"fmt"
	"strings"
	"testing"

	"github.com/charmbracelet/x/ansi"

	"github.com/batalabs/muxd/internal/domain"
)

// TestModel_StreamDone_ResizeDoesNotDuplicateReply streams a reply long
// enough to be flushed in parts, resizes, and checks every line still
// appears once.
func TestModel_StreamDone_ResizeDoesNotDuplicateReply(t *testing.T) {
	tests := []struct {
		name  string
		lines int
	}{
		{"short reply in one block", 3},
		{"long reply flushed in parts", 42},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			m := newTestModel(t)
			m.Session = &domain.Session{ID: "s1"}
			m.turnActive = true
			m = applyMsg(t, m, windowSize(100, 200))
			var reply strings.Builder
			for i := 1; i <= tc.lines; i++ {
				fmt.Fprintf(&reply, "reply line %03d\n", i)
				if i%5 == 0 {
					reply.WriteString("\n")
				}
			}
			m = applyMsg(t, m, StreamDeltaMsg{Text: reply.String()})
			m = applyMsg(t, m, StreamDoneMsg{})
			m = applyMsg(t, m, windowSize(90, 200))
			content := ansi.Strip(strings.Join(blockTexts(m), "\n"))
			for i := 1; i <= tc.lines; i++ {
				line := fmt.Sprintf("reply line %03d", i)
				if n := strings.Count(content, line); n != 1 {
					t.Fatalf("%q appears %d times after resize", line, n)
				}
			}
		})
	}
}

func blockTexts(m Model) []string {
	var out []string
	for _, b := range m.chatViewport.blocks {
		out = append(out, b.rendered)
	}
	return out
}
