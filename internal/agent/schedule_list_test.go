// Copyright (c) 2026 muxd.sh by Bata Labs
// SPDX-License-Identifier: MIT

package agent

import (
	"context"
	"testing"
	"time"

	"github.com/batalabs/muxd/internal/store"
)

// schedStore is a mockStore that also implements ScheduledToolJobStore, with
// an injectable list function. Tests use schedule_list as a built-in tool
// whose behaviour they control.
type schedStore struct {
	*mockStore
	list func(limit int) ([]store.ScheduledToolJob, error)
}

func (s *schedStore) CreateScheduledToolJob(string, map[string]any, time.Time, string) (string, error) {
	return "job-1", nil
}

func (s *schedStore) ListScheduledToolJobs(limit int) ([]store.ScheduledToolJob, error) {
	return s.list(limit)
}

func (s *schedStore) CancelScheduledToolJob(string) error { return nil }

func (s *schedStore) UpdateScheduledToolJob(string, map[string]any, *time.Time, *string) error {
	return nil
}

func TestNewToolContext_ListScheduledJobs(t *testing.T) {
	jobs := []store.ScheduledToolJob{
		{ID: "a", ToolName: "sms_send"},
		{ID: "b", ToolName: "__agent_task__"},
	}
	tests := []struct {
		name     string
		toolName string
		wantIDs  []string
	}{
		{name: "empty tool name lists every job", toolName: "", wantIDs: []string{"a", "b"}},
		{name: "tool name filters jobs", toolName: "sms_send", wantIDs: []string{"a"}},
		{name: "unknown tool name lists nothing", toolName: "nope", wantIDs: nil},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			svc := &Service{store: &schedStore{
				mockStore: newMockStore(),
				list:      func(int) ([]store.ScheduledToolJob, error) { return jobs, nil },
			}}
			svc.mu.Lock()
			toolCtx := svc.newToolContext(context.Background(), t.TempDir(), nil, nil)
			svc.mu.Unlock()
			got, err := toolCtx.ListScheduledJobs(tc.toolName, 10)
			if err != nil {
				t.Fatalf("ListScheduledJobs: %v", err)
			}
			var ids []string
			for _, j := range got {
				ids = append(ids, j.ID)
			}
			if len(ids) != len(tc.wantIDs) {
				t.Fatalf("got jobs %v, want %v", ids, tc.wantIDs)
			}
			for i := range ids {
				if ids[i] != tc.wantIDs[i] {
					t.Fatalf("got jobs %v, want %v", ids, tc.wantIDs)
				}
			}
		})
	}
}
