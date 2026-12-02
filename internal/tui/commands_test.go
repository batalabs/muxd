// Copyright (c) 2026 muxd.sh by Bata Labs
// SPDX-License-Identifier: MIT

package tui

import (
	"strings"
	"testing"

	"github.com/batalabs/muxd/internal/daemon"
)

func TestSlashCommand_Thinking_On(t *testing.T) {
	m := Model{thinkingDisplay: false}
	updated, _ := m.handleSlashCommand("/thinking on")
	m2 := updated.(Model)
	if !m2.thinkingDisplay {
		t.Fatalf("/thinking on should enable display")
	}
}

func TestSlashCommand_Thinking_Off(t *testing.T) {
	m := Model{thinkingDisplay: true}
	updated, _ := m.handleSlashCommand("/thinking off")
	m2 := updated.(Model)
	if m2.thinkingDisplay {
		t.Fatalf("/thinking off should disable display")
	}
}

func TestSlashCommand_Thinking_Toggle(t *testing.T) {
	m := Model{thinkingDisplay: false}
	updated, _ := m.handleSlashCommand("/thinking toggle")
	m2 := updated.(Model)
	if !m2.thinkingDisplay {
		t.Fatalf("/thinking toggle should enable display when off")
	}
	updated2, _ := m2.handleSlashCommand("/thinking toggle")
	m3 := updated2.(Model)
	if m3.thinkingDisplay {
		t.Fatalf("/thinking toggle should disable display when on")
	}
}

func TestSlashCommand_Thinking_NoArg_Toggles(t *testing.T) {
	m := Model{thinkingDisplay: false}
	updated, _ := m.handleSlashCommand("/thinking")
	m2 := updated.(Model)
	if !m2.thinkingDisplay {
		t.Fatalf("/thinking with no arg should toggle display (off -> on)")
	}
}

func TestSlashCommand_Thinking_BudgetParses(t *testing.T) {
	isolateConfig(t)
	m := Model{}
	updated, _ := m.handleSlashCommand("/thinking budget 8192")
	m2 := updated.(Model)
	if m2.thinkingBudgetPending != 8192 {
		t.Fatalf("/thinking budget should set pending budget to 8192, got %d", m2.thinkingBudgetPending)
	}
	if m2.Prefs.ThinkingBudget != 8192 {
		t.Fatalf("/thinking budget should set Prefs.ThinkingBudget to 8192, got %d", m2.Prefs.ThinkingBudget)
	}
}

func TestSlashCommand_Thinking_BudgetZero(t *testing.T) {
	isolateConfig(t)
	m := Model{}
	m.thinkingBudgetPending = 4096
	m.Prefs.ThinkingBudget = 4096
	updated, _ := m.handleSlashCommand("/thinking budget 0")
	m2 := updated.(Model)
	if m2.thinkingBudgetPending != 0 {
		t.Fatalf("/thinking budget 0 should set pending budget to 0, got %d", m2.thinkingBudgetPending)
	}
}

func TestModel_HandleSlashCommand_NoSession(t *testing.T) {
	// In Hub mode the TUI starts with a client but no session until a worker
	// is picked. Session-scoped commands must report that instead of panicking.
	tests := []struct {
		name  string
		input string
	}{
		{name: "branch", input: "/branch"},
		{name: "rename", input: "/rename new title"},
		{name: "refresh", input: "/refresh"},
		{name: "consult", input: "/consult what next?"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			m := Model{Daemon: daemon.NewDaemonClient(0), hubBaseURL: "http://hub.example"}
			updated, cmd := m.handleSlashCommand(tc.input)
			if updated.(Model).Session != nil {
				t.Fatal("session should still be nil")
			}
			if cmd == nil {
				t.Fatal("expected an error message command")
			}
			msg, ok := cmd().(AppendViewMsg)
			if !ok || !strings.Contains(msg.Text, "Pick a worker") {
				t.Fatalf("got %#v, want a pick-a-worker error", msg)
			}
		})
	}
}
