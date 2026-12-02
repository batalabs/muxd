// Copyright (c) 2026 muxd.sh by Bata Labs
// SPDX-License-Identifier: MIT

package tools

import (
	"errors"
	"testing"
	"time"
)

// ---------------------------------------------------------------------------
// isSchedulerAllowed
// ---------------------------------------------------------------------------

func TestIsSchedulerAllowed(t *testing.T) {
	tests := []struct {
		name     string
		toolName string
		ctx      *ToolContext
		want     bool
	}{
		{"empty tool name", "", nil, false},
		{"nil context", "sms_send", nil, false},
		{"empty allowed set", "sms_send", &ToolContext{ScheduledAllowed: map[string]bool{}}, false},
		{"tool allowed", "sms_send", &ToolContext{ScheduledAllowed: map[string]bool{"sms_send": true}}, true},
		{"tool not in allowed set", "bash", &ToolContext{ScheduledAllowed: map[string]bool{"sms_send": true}}, false},
		{"tool disabled", "sms_send", &ToolContext{
			ScheduledAllowed: map[string]bool{"sms_send": true},
			Disabled:         map[string]bool{"sms_send": true},
		}, false},
		{"case insensitive", "SMS_SEND", &ToolContext{ScheduledAllowed: map[string]bool{"sms_send": true}}, true},
		{"agent task bypasses allowlist", AgentTaskToolName, nil, true},
		{"agent task bypasses allowlist with empty context", AgentTaskToolName, &ToolContext{}, true},
		{"agent task bypasses even with empty allowed set", AgentTaskToolName, &ToolContext{ScheduledAllowed: map[string]bool{}}, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := isSchedulerAllowed(tt.toolName, tt.ctx)
			if got != tt.want {
				t.Errorf("isSchedulerAllowed(%q, ...) = %v, want %v", tt.toolName, got, tt.want)
			}
		})
	}
}

// ---------------------------------------------------------------------------
// nextRecurringTime
// ---------------------------------------------------------------------------

func TestNextRecurringTime(t *testing.T) {
	base := time.Date(2026, 2, 20, 10, 0, 0, 0, time.UTC)
	tests := []struct {
		name       string
		recurrence string
		now        time.Time
		want       time.Time
		recurring  bool
	}{
		{"daily on time adds 24 hours", "daily", base, base.Add(24 * time.Hour), true},
		{"hourly on time adds 1 hour", "hourly", base, base.Add(time.Hour), true},
		{"case insensitive", "  DAILY  ", base, base.Add(24 * time.Hour), true},
		{"daily after downtime skips to the next slot", "daily", base.Add(5*24*time.Hour + 3*time.Hour), base.Add(6 * 24 * time.Hour), true},
		{"hourly after downtime skips to the next slot", "hourly", base.Add(10*time.Hour + 30*time.Minute), base.Add(11 * time.Hour), true},
		{"now exactly on a slot moves past it", "hourly", base.Add(3 * time.Hour), base.Add(4 * time.Hour), true},
		{"once returns false", "once", base, time.Time{}, false},
		{"empty returns false", "", base, time.Time{}, false},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			next, ok := nextRecurringTime(tc.recurrence, base, tc.now)
			if ok != tc.recurring {
				t.Fatalf("recurring = %v, want %v", ok, tc.recurring)
			}
			if ok && !next.Equal(tc.want) {
				t.Errorf("next = %v, want %v", next, tc.want)
			}
		})
	}
}

// ---------------------------------------------------------------------------
// NewToolCallScheduler + Start/Stop
// ---------------------------------------------------------------------------

func TestToolCallScheduler_StartStop(t *testing.T) {
	st := &fakeSchedulerStore{}
	s := NewToolCallScheduler(st, 50*time.Millisecond, nil, func(call ScheduledToolCall, ctx *ToolContext) (string, bool, error) {
		return "ok", false, nil
	})
	s.Start()
	// Double-start should be a no-op.
	s.Start()
	time.Sleep(100 * time.Millisecond)
	s.Stop()
	// Double-stop should be a no-op.
	s.Stop()
}

func TestNewToolCallScheduler_defaultInterval(t *testing.T) {
	s := NewToolCallScheduler(nil, 0, nil, nil)
	if s.interval != time.Minute {
		t.Errorf("expected default interval of 1 minute, got %v", s.interval)
	}
}

// ---------------------------------------------------------------------------
// fakeSchedulerStore
// ---------------------------------------------------------------------------

type fakeSchedulerStore struct {
	dueJobs        []ScheduledToolCall
	succeededIDs   []string
	failedIDs      []string
	rescheduledIDs []string
	rescheduledFor []time.Time
}

func (f *fakeSchedulerStore) DueScheduledToolCalls(now time.Time, limit int) ([]ScheduledToolCall, error) {
	return append([]ScheduledToolCall(nil), f.dueJobs...), nil
}

func (f *fakeSchedulerStore) ClaimScheduledToolCall(call ScheduledToolCall, _ time.Time) (ScheduledToolCall, bool, error) {
	return call, true, nil
}

func (f *fakeSchedulerStore) MarkScheduledToolCallSucceeded(call ScheduledToolCall, result string, completedAt time.Time) error {
	f.succeededIDs = append(f.succeededIDs, call.ID)
	return nil
}

func (f *fakeSchedulerStore) MarkScheduledToolCallFailed(call ScheduledToolCall, errText, result string, attemptedAt time.Time) error {
	f.failedIDs = append(f.failedIDs, call.ID)
	return nil
}

func (f *fakeSchedulerStore) RescheduleScheduledToolCall(call ScheduledToolCall, next time.Time) error {
	f.rescheduledIDs = append(f.rescheduledIDs, call.ID)
	f.rescheduledFor = append(f.rescheduledFor, next)
	return nil
}

func TestToolCallScheduler_RunOnce(t *testing.T) {
	t.Run("runs allowed job successfully", func(t *testing.T) {
		st := &fakeSchedulerStore{
			dueJobs: []ScheduledToolCall{
				{ID: "a", ToolName: "sms_send", ToolInput: map[string]any{"text": "hello"}, ScheduledFor: time.Now().Add(-time.Minute), Recurrence: "once"},
			},
		}
		s := NewToolCallScheduler(st, time.Minute, func() *ToolContext {
			return &ToolContext{
				ScheduledAllowed: map[string]bool{"sms_send": true},
				Disabled:         map[string]bool{},
			}
		}, func(call ScheduledToolCall, ctx *ToolContext) (string, bool, error) {
			return "ok", false, nil
		})
		if err := s.RunOnce(); err != nil {
			t.Fatalf("RunOnce error: %v", err)
		}
		if len(st.succeededIDs) != 1 || st.succeededIDs[0] != "a" {
			t.Fatalf("succeededIDs = %v", st.succeededIDs)
		}
	})

	t.Run("blocks disallowed tool", func(t *testing.T) {
		st := &fakeSchedulerStore{
			dueJobs: []ScheduledToolCall{
				{ID: "b", ToolName: "bash", ToolInput: map[string]any{"command": "echo hi"}, ScheduledFor: time.Now().Add(-time.Minute), Recurrence: "once"},
			},
		}
		s := NewToolCallScheduler(st, time.Minute, func() *ToolContext {
			return &ToolContext{
				ScheduledAllowed: map[string]bool{"sms_send": true},
			}
		}, func(call ScheduledToolCall, ctx *ToolContext) (string, bool, error) {
			return "should-not-run", false, nil
		})
		if err := s.RunOnce(); err != nil {
			t.Fatalf("RunOnce error: %v", err)
		}
		if len(st.failedIDs) != 1 || st.failedIDs[0] != "b" {
			t.Fatalf("failedIDs = %v", st.failedIDs)
		}
	})

	t.Run("marks failure on executor error", func(t *testing.T) {
		st := &fakeSchedulerStore{
			dueJobs: []ScheduledToolCall{
				{ID: "c", ToolName: "sms_send", ToolInput: map[string]any{"text": "hello"}, ScheduledFor: time.Now().Add(-time.Minute), Recurrence: "once"},
			},
		}
		s := NewToolCallScheduler(st, time.Minute, func() *ToolContext {
			return &ToolContext{ScheduledAllowed: map[string]bool{"sms_send": true}}
		}, func(call ScheduledToolCall, ctx *ToolContext) (string, bool, error) {
			return "", false, errors.New("boom")
		})
		if err := s.RunOnce(); err != nil {
			t.Fatalf("RunOnce error: %v", err)
		}
		if len(st.failedIDs) != 1 || st.failedIDs[0] != "c" {
			t.Fatalf("failedIDs = %v", st.failedIDs)
		}
	})

	t.Run("reschedules recurring on success", func(t *testing.T) {
		st := &fakeSchedulerStore{
			dueJobs: []ScheduledToolCall{
				{ID: "d", ToolName: "sms_send", ToolInput: map[string]any{"text": "hello"}, ScheduledFor: time.Now().Add(-time.Minute), Recurrence: "daily"},
			},
		}
		s := NewToolCallScheduler(st, time.Minute, func() *ToolContext {
			return &ToolContext{ScheduledAllowed: map[string]bool{"sms_send": true}}
		}, func(call ScheduledToolCall, ctx *ToolContext) (string, bool, error) {
			return "ok", false, nil
		})
		if err := s.RunOnce(); err != nil {
			t.Fatalf("RunOnce error: %v", err)
		}
		if len(st.rescheduledIDs) != 1 || st.rescheduledIDs[0] != "d" {
			t.Fatalf("rescheduledIDs = %v", st.rescheduledIDs)
		}
	})
}

func TestToolCallScheduler_RecurringFailureReschedules(t *testing.T) {
	now := time.Date(2026, 3, 10, 12, 0, 0, 0, time.UTC)
	origNow := nowFunc
	t.Cleanup(func() { nowFunc = origNow })
	nowFunc = func() time.Time { return now }

	missed := now.Add(-3*24*time.Hour - 2*time.Hour) // daily slot at 10:00, three days ago
	tests := []struct {
		name       string
		recurrence string
		allowed    bool
		exec       ScheduledToolCallExecutor
		wantFailed bool
		wantNext   []time.Time
	}{
		{
			name: "executor error still reschedules", recurrence: "daily", allowed: true, wantFailed: true,
			exec:     func(ScheduledToolCall, *ToolContext) (string, bool, error) { return "", false, errors.New("boom") },
			wantNext: []time.Time{now.Add(22 * time.Hour)},
		},
		{
			name: "tool error result still reschedules", recurrence: "daily", allowed: true, wantFailed: true,
			exec:     func(ScheduledToolCall, *ToolContext) (string, bool, error) { return "bad", true, nil },
			wantNext: []time.Time{now.Add(22 * time.Hour)},
		},
		{
			name: "policy block still reschedules", recurrence: "daily", allowed: false, wantFailed: true,
			exec:     func(ScheduledToolCall, *ToolContext) (string, bool, error) { return "", false, nil },
			wantNext: []time.Time{now.Add(22 * time.Hour)},
		},
		{
			name: "success after downtime skips missed runs", recurrence: "daily", allowed: true,
			exec:     func(ScheduledToolCall, *ToolContext) (string, bool, error) { return "ok", false, nil },
			wantNext: []time.Time{now.Add(22 * time.Hour)},
		},
		{
			name: "one-off failure is not rescheduled", recurrence: "once", allowed: true, wantFailed: true,
			exec: func(ScheduledToolCall, *ToolContext) (string, bool, error) { return "", false, errors.New("boom") },
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			st := &fakeSchedulerStore{dueJobs: []ScheduledToolCall{
				{ID: "r", ToolName: "sms_send", ScheduledFor: missed, Recurrence: tc.recurrence},
			}}
			s := NewToolCallScheduler(st, time.Minute, func() *ToolContext {
				return &ToolContext{ScheduledAllowed: map[string]bool{"sms_send": tc.allowed}}
			}, tc.exec)
			if err := s.RunOnce(); err != nil {
				t.Fatalf("RunOnce: %v", err)
			}
			if got := len(st.failedIDs) == 1; got != tc.wantFailed {
				t.Fatalf("failedIDs = %v, wantFailed %v", st.failedIDs, tc.wantFailed)
			}
			if len(st.rescheduledFor) != len(tc.wantNext) {
				t.Fatalf("rescheduledFor = %v, want %v", st.rescheduledFor, tc.wantNext)
			}
			for i := range tc.wantNext {
				if !st.rescheduledFor[i].Equal(tc.wantNext[i]) {
					t.Errorf("next run = %v, want %v", st.rescheduledFor[i], tc.wantNext[i])
				}
			}
		})
	}
}
