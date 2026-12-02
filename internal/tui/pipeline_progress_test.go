// Copyright (c) 2026 muxd.sh by Bata Labs
// SPDX-License-Identifier: MIT

package tui

import (
	"strings"
	"testing"
	"time"

	"github.com/batalabs/muxd/internal/sse"
)

func TestPipelineProgressMsg(t *testing.T) {
	msg := pipelineProgressMsg([]sse.PipelineTask{
		{ID: "a", Description: "scan repo", Status: "running", Activity: "Reading a.go", ElapsedMs: 12000},
		{ID: "b", Description: "fix tests", Status: "timed_out", ElapsedMs: 600000, Error: "task did not finish within its 10m0s time limit"},
		{ID: "c", Description: "write docs", Status: "pending", DependsOn: []string{"b"}},
		{ID: "d", Description: "lint", Status: "done", ElapsedMs: 3000},
	})
	if got := msg.Results["a"].Duration; got != 12*time.Second {
		t.Errorf("elapsed = %s, want 12s", got)
	}
	if msg.Results["b"].Err == nil || len(msg.Deps["c"]) != 1 {
		t.Fatalf("conversion lost the error or dependencies: %+v", msg)
	}

	out := RenderPipelineDAGWithSpinner(msg.Results, msg.Deps, 160, "")
	tests := []struct {
		name string
		want string
	}{
		{"running task shows its activity", "Reading a.go"},
		{"running task shows elapsed time", "12.0s"},
		{"timed-out task is labeled", "[timed out]"},
		{"timed-out task shows why", "10m0s time limit"},
		{"waiting task is labeled", "[waiting]"},
		{"timed-out icon", "⧖"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if !strings.Contains(out, tt.want) {
				t.Errorf("render lacks %q:\n%s", tt.want, out)
			}
		})
	}
}
