// Copyright (c) 2026 muxd.sh by Bata Labs
// SPDX-License-Identifier: MIT

package store

import (
	"strings"
	"testing"
	"time"
)

func TestStore_ScheduledToolJobs(t *testing.T) {
	s := testStore(t)

	now := time.Now().UTC()
	id, err := s.CreateScheduledToolJob("sms_send", map[string]any{"text": "hello"}, now.Add(2*time.Minute), "once")
	if err != nil {
		t.Fatalf("CreateScheduledToolJob: %v", err)
	}
	if id == "" {
		t.Fatal("expected non-empty id")
	}

	items, err := s.ListScheduledToolJobs(10)
	if err != nil {
		t.Fatalf("ListScheduledToolJobs: %v", err)
	}
	if len(items) == 0 {
		t.Fatal("expected scheduled tool jobs in list")
	}
	if items[0].ToolName == "" {
		t.Fatal("expected tool_name to be populated")
	}

	due, err := s.DueScheduledToolJobs(now.Add(5*time.Minute), 10)
	if err != nil {
		t.Fatalf("DueScheduledToolJobs: %v", err)
	}
	if len(due) == 0 {
		t.Fatal("expected due scheduled tool jobs")
	}

	if err := s.MarkScheduledToolJobSucceeded(id, "ok", now); err != nil {
		t.Fatalf("MarkScheduledToolJobSucceeded: %v", err)
	}
	if err := s.RescheduleScheduledToolJob(id, now.Add(24*time.Hour)); err != nil {
		t.Fatalf("RescheduleScheduledToolJob: %v", err)
	}
	if err := s.MarkScheduledToolJobFailed(id, "test failure", "err", now); err != nil {
		t.Fatalf("MarkScheduledToolJobFailed: %v", err)
	}
	if err := s.CancelScheduledToolJob(id); err != nil {
		t.Fatalf("CancelScheduledToolJob: %v", err)
	}
}

func TestStore_UpdateScheduledToolJob(t *testing.T) {
	s := testStore(t)

	now := time.Now().UTC()
	id, err := s.CreateScheduledToolJob("sms_send", map[string]any{"text": "original"}, now.Add(2*time.Minute), "once")
	if err != nil {
		t.Fatalf("CreateScheduledToolJob: %v", err)
	}

	t.Run("updates tool input", func(t *testing.T) {
		newInput := map[string]any{"text": "updated tweet"}
		if err := s.UpdateScheduledToolJob(id, newInput, nil, nil); err != nil {
			t.Fatalf("UpdateScheduledToolJob: %v", err)
		}
		items, err := s.ListScheduledToolJobs(10)
		if err != nil {
			t.Fatalf("ListScheduledToolJobs: %v", err)
		}
		if len(items) == 0 {
			t.Fatal("expected at least one job")
		}
		got, _ := items[0].ToolInput["text"].(string)
		if got != "updated tweet" {
			t.Errorf("text = %q, want %q", got, "updated tweet")
		}
	})

	t.Run("updates scheduled time", func(t *testing.T) {
		newTime := now.Add(1 * time.Hour)
		if err := s.UpdateScheduledToolJob(id, nil, &newTime, nil); err != nil {
			t.Fatalf("UpdateScheduledToolJob: %v", err)
		}
		items, err := s.ListScheduledToolJobs(10)
		if err != nil {
			t.Fatalf("ListScheduledToolJobs: %v", err)
		}
		if items[0].ScheduledFor.Before(now.Add(50 * time.Minute)) {
			t.Errorf("scheduled_for not updated: %s", items[0].ScheduledFor)
		}
	})

	t.Run("updates recurrence", func(t *testing.T) {
		rec := "daily"
		if err := s.UpdateScheduledToolJob(id, nil, nil, &rec); err != nil {
			t.Fatalf("UpdateScheduledToolJob: %v", err)
		}
		items, err := s.ListScheduledToolJobs(10)
		if err != nil {
			t.Fatalf("ListScheduledToolJobs: %v", err)
		}
		if items[0].Recurrence != "daily" {
			t.Errorf("recurrence = %q, want %q", items[0].Recurrence, "daily")
		}
	})

	t.Run("does not update non-pending jobs", func(t *testing.T) {
		// Cancel the job first
		if err := s.CancelScheduledToolJob(id); err != nil {
			t.Fatalf("CancelScheduledToolJob: %v", err)
		}
		newInput := map[string]any{"text": "should not work"}
		if err := s.UpdateScheduledToolJob(id, newInput, nil, nil); err != nil {
			t.Fatalf("UpdateScheduledToolJob: %v", err)
		}
		items, err := s.ListScheduledToolJobs(10)
		if err != nil {
			t.Fatalf("ListScheduledToolJobs: %v", err)
		}
		got, _ := items[0].ToolInput["text"].(string)
		if got == "should not work" {
			t.Error("should not have updated a canceled job")
		}
	})

	t.Run("returns error with no fields", func(t *testing.T) {
		err := s.UpdateScheduledToolJob(id, nil, nil, nil)
		if err == nil {
			t.Fatal("expected error for no fields")
		}
	})
}

func TestTruncateStoreText(t *testing.T) {
	tests := []struct {
		name   string
		input  string
		limit  int
		expect string
	}{
		{"short string", "hello", 10, "hello"},
		{"exact limit", "hello", 5, "hello"},
		{"over limit", "hello world", 5, "hello..."},
		{"empty", "", 5, ""},
		{"one over", "abcdef", 5, "abcde..."},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := truncateStoreText(tt.input, tt.limit)
			if got != tt.expect {
				t.Errorf("truncateStoreText(%q, %d) = %q, want %q", tt.input, tt.limit, got, tt.expect)
			}
		})
	}
}

func TestParseAnyTime(t *testing.T) {
	tests := []struct {
		name    string
		input   string
		wantErr bool
	}{
		{"RFC3339", "2024-06-15T10:30:00Z", false},
		{"SQLite datetime", "2024-06-15 10:30:00", false},
		{"invalid", "not-a-time", true},
		{"empty", "", true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result, err := parseAnyTime(tt.input)
			if tt.wantErr {
				if err == nil {
					t.Error("expected error")
				}
				return
			}
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if result.Year() != 2024 || result.Month() != 6 || result.Day() != 15 {
				t.Errorf("parsed time = %v", result)
			}
		})
	}
}

func TestParseOptionalTime(t *testing.T) {
	tests := []struct {
		name   string
		input  string
		wantOK bool
	}{
		{"valid RFC3339", "2024-06-15T10:30:00Z", true},
		{"valid SQLite", "2024-06-15 10:30:00", true},
		{"empty", "", false},
		{"whitespace only", "   ", false},
		{"invalid", "garbage", false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, ok := parseOptionalTime(tt.input)
			if ok != tt.wantOK {
				t.Errorf("parseOptionalTime(%q) ok = %v, want %v", tt.input, ok, tt.wantOK)
			}
		})
	}
}

func TestStore_ListScheduledToolJobs_defaultLimit(t *testing.T) {
	s := testStore(t)
	// With no jobs, zero limit should default to 50 and return empty.
	items, err := s.ListScheduledToolJobs(0)
	if err != nil {
		t.Fatalf("ListScheduledToolJobs(0): %v", err)
	}
	if len(items) != 0 {
		t.Errorf("expected 0 items, got %d", len(items))
	}
}

func TestStore_DueScheduledToolJobs_defaultLimit(t *testing.T) {
	s := testStore(t)
	items, err := s.DueScheduledToolJobs(time.Now(), 0)
	if err != nil {
		t.Fatalf("DueScheduledToolJobs(0): %v", err)
	}
	if len(items) != 0 {
		t.Errorf("expected 0 items, got %d", len(items))
	}
}

func TestStore_CreateScheduledToolJob_emptyRecurrence(t *testing.T) {
	s := testStore(t)
	id, err := s.CreateScheduledToolJob("test_tool", map[string]any{"key": "val"}, time.Now().Add(time.Hour), "")
	if err != nil {
		t.Fatalf("CreateScheduledToolJob: %v", err)
	}
	items, err := s.ListScheduledToolJobs(10)
	if err != nil {
		t.Fatalf("ListScheduledToolJobs: %v", err)
	}
	var found *ScheduledToolJob
	for i := range items {
		if items[i].ID == id {
			found = &items[i]
			break
		}
	}
	if found == nil {
		t.Fatal("job not found")
	}
	if found.Recurrence != "once" {
		t.Errorf("Recurrence = %q, want %q", found.Recurrence, "once")
	}
}

func TestStore_MarkScheduledToolJobSucceeded_truncatesResult(t *testing.T) {
	s := testStore(t)
	now := time.Now().UTC()
	id, err := s.CreateScheduledToolJob("tool", map[string]any{}, now.Add(-time.Minute), "once")
	if err != nil {
		t.Fatalf("CreateScheduledToolJob: %v", err)
	}

	longResult := strings.Repeat("x", 5000)
	if err := s.MarkScheduledToolJobSucceeded(id, longResult, now); err != nil {
		t.Fatalf("MarkScheduledToolJobSucceeded: %v", err)
	}

	items, err := s.ListScheduledToolJobs(10)
	if err != nil {
		t.Fatalf("ListScheduledToolJobs: %v", err)
	}
	for _, item := range items {
		if item.ID == id {
			if len(item.LastResult) > 4010 {
				t.Errorf("result not truncated: len = %d", len(item.LastResult))
			}
			return
		}
	}
	t.Fatal("job not found after marking succeeded")
}

func TestStore_MarkScheduledToolJobFailed_truncatesError(t *testing.T) {
	s := testStore(t)
	now := time.Now().UTC()
	id, err := s.CreateScheduledToolJob("tool", map[string]any{}, now.Add(-time.Minute), "once")
	if err != nil {
		t.Fatalf("CreateScheduledToolJob: %v", err)
	}

	longErr := strings.Repeat("e", 3000)
	longResult := strings.Repeat("r", 5000)
	if err := s.MarkScheduledToolJobFailed(id, longErr, longResult, now); err != nil {
		t.Fatalf("MarkScheduledToolJobFailed: %v", err)
	}

	items, err := s.ListScheduledToolJobs(10)
	if err != nil {
		t.Fatalf("ListScheduledToolJobs: %v", err)
	}
	for _, item := range items {
		if item.ID == id {
			if len(item.LastError) > 2010 {
				t.Errorf("error not truncated: len = %d", len(item.LastError))
			}
			if len(item.LastResult) > 4010 {
				t.Errorf("result not truncated: len = %d", len(item.LastResult))
			}
			return
		}
	}
	t.Fatal("job not found")
}

func TestStore_ScheduledToolJob_optionalTimesParsed(t *testing.T) {
	s := testStore(t)
	now := time.Now().UTC()

	id, err := s.CreateScheduledToolJob("tool", map[string]any{"k": "v"}, now.Add(-time.Minute), "daily")
	if err != nil {
		t.Fatalf("CreateScheduledToolJob: %v", err)
	}

	// Mark succeeded to populate last_attempt_at and completed_at.
	if err := s.MarkScheduledToolJobSucceeded(id, "done", now); err != nil {
		t.Fatalf("MarkScheduledToolJobSucceeded: %v", err)
	}

	items, err := s.ListScheduledToolJobs(10)
	if err != nil {
		t.Fatalf("ListScheduledToolJobs: %v", err)
	}
	for _, item := range items {
		if item.ID == id {
			if item.LastAttemptAt == nil {
				t.Error("expected LastAttemptAt to be populated")
			}
			if item.CompletedAt == nil {
				t.Error("expected CompletedAt to be populated")
			}
			if item.AttemptCount != 1 {
				t.Errorf("AttemptCount = %d, want 1", item.AttemptCount)
			}
			if item.Status != "completed" {
				t.Errorf("Status = %q, want completed", item.Status)
			}
			return
		}
	}
	t.Fatal("job not found")
}

func TestStore_CreateScheduledToolJob_normalizesName(t *testing.T) {
	s := testStore(t)
	id, err := s.CreateScheduledToolJob("  SMS_SEND  ", map[string]any{}, time.Now().Add(time.Hour), "once")
	if err != nil {
		t.Fatalf("CreateScheduledToolJob: %v", err)
	}
	items, err := s.ListScheduledToolJobs(10)
	if err != nil {
		t.Fatalf("ListScheduledToolJobs: %v", err)
	}
	for _, item := range items {
		if item.ID == id {
			if item.ToolName != "sms_send" {
				t.Errorf("ToolName = %q, want %q", item.ToolName, "sms_send")
			}
			return
		}
	}
	t.Fatal("job not found")
}

func TestStore_RescheduleScheduledToolJob_KeepsLastError(t *testing.T) {
	s := testStore(t)
	now := time.Now().UTC()
	id, err := s.CreateScheduledToolJob("sms_send", map[string]any{"text": "hi"}, now, "daily")
	if err != nil {
		t.Fatalf("CreateScheduledToolJob: %v", err)
	}
	if err := s.MarkScheduledToolJobFailed(id, "provider down", "", now); err != nil {
		t.Fatalf("MarkScheduledToolJobFailed: %v", err)
	}
	if err := s.RescheduleScheduledToolJob(id, now.Add(24*time.Hour)); err != nil {
		t.Fatalf("RescheduleScheduledToolJob: %v", err)
	}
	items, err := s.ListScheduledToolJobs(10)
	if err != nil {
		t.Fatalf("ListScheduledToolJobs: %v", err)
	}
	if len(items) != 1 || items[0].Status != "pending" || items[0].LastError != "provider down" {
		t.Fatalf("job = %+v, want pending with last_error kept", items)
	}
}
