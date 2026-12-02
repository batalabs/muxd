// Copyright (c) 2026 muxd.sh by Bata Labs
// SPDX-License-Identifier: MIT

package tui

import (
	"errors"
	"io"
	"sync/atomic"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/batalabs/muxd/internal/domain"
	"github.com/batalabs/muxd/internal/tools"
)

// TestModel_WorkingTickStopsWhenIdle checks that the working animation
// started for a turn ends once the turn does, however it ends.
func TestModel_WorkingTickStopsWhenIdle(t *testing.T) {
	tests := []struct {
		name string
		end  func(m Model) Model
	}{
		{"interrupted with esc", func(m Model) Model {
			next, _, _ := m.interruptTurn()
			return next
		}},
		{"stream error", func(m Model) Model {
			next, _ := m.handleStreamDone(StreamDoneMsg{Err: errors.New("connection reset")})
			return next.(Model)
		}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			m := newTestModel(t)
			m.Session = &domain.Session{ID: "s1"}
			m.turnActive = true
			m.startThinkTick()
			next, _ := m.handleToolStatus(ToolStatusMsg{Name: "bash", Input: map[string]any{"command": "sleep 60"}})
			m = tc.end(next.(Model))
			if _, cmd := m.Update(thinkTickMsg{gen: m.thinkGen}); cmd != nil {
				t.Error("working tick keeps running after the turn ended")
			}
		})
	}
}

// TestModel_ThinkTickSingleChain checks that restarting a turn while the
// previous tick is still in flight does not leave two tick chains running.
func TestModel_ThinkTickSingleChain(t *testing.T) {
	m := newTestModel(t)
	m.Session = &domain.Session{ID: "s1"}
	m.turnActive = true
	stale := m.startThinkTick()
	staleMsg := runTick(t, stale)

	// A permission prompt pauses the turn and is answered before the
	// in-flight tick lands.
	next, _ := m.handleAskUser(AskUserMsg{AskID: "a1", Prompt: permissionPrefix + "bash?\n  command: ls"})
	next, resumed := next.(Model).sendAskAnswer("allow", "")
	m = next.(Model)
	if resumed == nil {
		t.Fatal("answering should resume the turn")
	}
	if _, cmd := m.Update(staleMsg); cmd != nil {
		t.Error("the tick from before the prompt started a second chain")
	}
	if _, cmd := m.Update(thinkTickMsg{gen: m.thinkGen}); cmd == nil {
		t.Error("the current chain stopped")
	}
}

// runTick runs a tea.Tick command and returns its message.
func runTick(t *testing.T, cmd tea.Cmd) tea.Msg {
	t.Helper()
	if cmd == nil {
		t.Fatal("no tick command")
	}
	return cmd()
}

// TestModel_SpinnerTick_StaleTickDropped checks that a spinner tick from an
// older chain ends instead of starting another chain.
func TestModel_SpinnerTick_StaleTickDropped(t *testing.T) {
	m := newTestModel(t)
	m.turnActive = true
	m.pipelineActive, m.pipelineResults = true, map[string]*tools.PipelineResultInfo{}
	next, cmd := m.Update(m.spinner.Tick())
	if cmd == nil {
		t.Fatal("the spinner chain did not start")
	}
	tick := runTick(t, cmd) // tagged, as every tick after the first is
	next, cmd = next.Update(tick)
	if cmd == nil {
		t.Fatal("the current spinner chain stopped")
	}
	if _, cmd := next.Update(tick); cmd != nil {
		t.Error("a stale spinner tick started a second chain")
	}
}

// TestModel_ToolStart_StartsNoTickChain checks that a tool starting does
// not start its own redraw chain; the turn's working tick already redraws.
func TestModel_ToolStart_StartsNoTickChain(t *testing.T) {
	m := newTestModel(t)
	m.Session = &domain.Session{ID: "s1"}
	m.turnActive = true
	if _, cmd := m.handleToolStatus(ToolStatusMsg{Name: "bash", Input: map[string]any{"command": "ls"}}); cmd != nil {
		t.Error("a tool start scheduled a tick")
	}
}

// countingModel counts the updates a running program makes, which is how
// often it redraws.
type countingModel struct {
	Model
	updates *atomic.Int32
	init    tea.Cmd
}

func (c countingModel) Init() tea.Cmd { return c.init }

func (c countingModel) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	c.updates.Add(1)
	next, cmd := c.Model.Update(msg)
	c.Model = next.(Model)
	return c, cmd
}

// TestProgram_RedrawRate runs the model in a real program for a second and
// checks that an idle terminal only blinks the cursor and a working one
// runs a single animation chain, however many tools start.
func TestProgram_RedrawRate(t *testing.T) {
	if testing.Short() {
		t.Skip("timing test")
	}
	tests := []struct {
		name    string
		working bool
		max     int32
	}{
		{"idle", false, 6},
		{"working with tools starting", true, 20},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			m := newTestModel(t)
			m.Session = &domain.Session{ID: "s1"}
			init := tea.Batch(m.spinner.Tick, cursorBlinkCmd())
			if tc.working {
				m.turnActive = true
				init = tea.Batch(init, m.startThinkTick())
			}
			cm := countingModel{Model: m, updates: new(atomic.Int32), init: init}
			p := tea.NewProgram(cm, tea.WithInput(nil), tea.WithOutput(io.Discard), tea.WithoutSignalHandler())
			done := make(chan struct{})
			go func() {
				defer close(done)
				if _, err := p.Run(); err != nil {
					t.Errorf("program: %v", err)
				}
			}()
			p.Send(tea.WindowSizeMsg{Width: 100, Height: 30})
			sent := int32(1)
			if tc.working {
				for i := 0; i < 5; i++ {
					p.Send(ToolStatusMsg{Name: "bash", Input: map[string]any{"command": "sleep 9"}})
					sent++
				}
			}
			time.Sleep(time.Second)
			got := cm.updates.Load() - sent
			p.Quit()
			<-done
			if got > tc.max {
				t.Errorf("%d redraws in a second, want at most %d", got, tc.max)
			}
		})
	}
}
