// Copyright (c) 2026 muxd.sh by Bata Labs
// SPDX-License-Identifier: MIT

package store

import (
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func TestScheduledOccurrenceCanOnlyBeClaimedOnce(t *testing.T) {
	s := testStore(t)
	s.db.SetMaxOpenConns(1)
	when := time.Now().UTC().Truncate(time.Second)
	id, err := s.CreateScheduledToolJob("file_read", map[string]any{"path": "fixture"}, when, "once")
	if err != nil {
		t.Fatal(err)
	}
	var claims atomic.Int32
	var wg sync.WaitGroup
	for range 2 {
		wg.Go(func() {
			job, claimed, err := s.ClaimScheduledToolJob(id, when, when, "before")
			if err != nil {
				t.Errorf("claim failed: %v", err)
			}
			if claimed {
				claims.Add(1)
				if job.Status != "running" {
					t.Errorf("claimed job has status %q", job.Status)
				}
			}
		})
	}
	wg.Wait()
	if got := claims.Load(); got != 1 {
		t.Fatalf("expected one execution, got %d", got)
	}
	if err := s.ReconcileScheduledToolJobs("after"); err != nil {
		t.Fatal(err)
	}
	jobs, err := s.ListScheduledToolJobs(2)
	if err != nil || len(jobs) != 1 || jobs[0].Status != "uncertain" {
		t.Fatalf("interrupted occurrence was not preserved as uncertain: %v", err)
	}
	if err := s.CancelScheduledToolJob(id); err != nil {
		t.Fatal(err)
	}
	due, err := s.DueScheduledToolJobs(when.Add(time.Hour), 10)
	if err != nil || len(due) != 0 {
		t.Fatalf("an interrupted occurrence should not be queued again: %v", err)
	}
}
