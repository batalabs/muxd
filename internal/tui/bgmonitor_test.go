// Copyright (c) 2026 muxd.sh by Bata Labs
// SPDX-License-Identifier: MIT

package tui

import (
	"testing"

	"github.com/batalabs/muxd/internal/daemon"
)

func TestParseBgJobStarted(t *testing.T) {
	result := "Started background job bg-2\ncommand: npm run dev\nUse bash_output with job_id=bg-2 to read output."
	id, cmd := parseBgJobStarted(result)
	if id != "bg-2" {
		t.Fatalf("id = %q, want bg-2", id)
	}
	if cmd != "npm run dev" {
		t.Fatalf("cmd = %q, want npm run dev", cmd)
	}
}

func TestHandleBackgroundJobsStopsWhenIdle(t *testing.T) {
	m := Model{
		bgRunningJobs: []daemon.BackgroundJobStatus{{ID: "bg-1", Running: true}},
		bgPollMisses:  2,
	}
	out, cmd := m.handleBackgroundJobs(BackgroundJobsMsg{})
	nm := out.(Model)
	if len(nm.bgRunningJobs) != 0 {
		t.Fatalf("expected jobs cleared after misses, got %v", nm.bgRunningJobs)
	}
	if cmd != nil {
		t.Fatal("expected no further poll when stopped")
	}
}
