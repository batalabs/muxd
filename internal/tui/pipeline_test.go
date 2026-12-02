// Copyright (c) 2026 muxd.sh by Bata Labs
// SPDX-License-Identifier: MIT

package tui

import (
	"strings"
	"testing"
	"time"

	"github.com/batalabs/muxd/internal/tools"
)

func TestRenderPipelineDAG_Compact(t *testing.T) {
	results := map[string]*tools.PipelineResultInfo{
		"a": {ID: "a", Description: "fetch data", Status: "done", Duration: 1200 * time.Millisecond},
		"b": {ID: "b", Description: "process data", Status: "running"},
		"c": {ID: "c", Description: "write output", Status: "pending"},
	}
	deps := map[string][]string{
		"a": {},
		"b": {"a"},
		"c": {"b"},
	}

	out := renderPipelineDAG(results, deps, 120)

	t.Run("contains pipeline header", func(t *testing.T) {
		if !strings.Contains(out, "Pipeline") {
			t.Errorf("expected 'Pipeline' header, got: %s", out)
		}
	})

	t.Run("compact mode uses arrow connector", func(t *testing.T) {
		// Should contain the arrow connector ──▶ (or a wrapped version)
		if !strings.Contains(out, "▶") {
			t.Errorf("expected arrow connector in compact mode, got: %s", out)
		}
	})

	t.Run("contains all task descriptions", func(t *testing.T) {
		for _, desc := range []string{"fetch data", "process data", "write output"} {
			if !strings.Contains(out, desc) {
				t.Errorf("expected task description %q, got: %s", desc, out)
			}
		}
	})

	t.Run("contains status icons", func(t *testing.T) {
		if !strings.Contains(out, "✓") {
			t.Errorf("expected done icon ✓, got: %s", out)
		}
		if !strings.Contains(out, "●") {
			t.Errorf("expected running icon ●, got: %s", out)
		}
		if !strings.Contains(out, "○") {
			t.Errorf("expected pending icon ○, got: %s", out)
		}
	})
}

func TestRenderPipelineDAG_Full(t *testing.T) {
	results := map[string]*tools.PipelineResultInfo{
		"a": {ID: "a", Description: "task one", Status: "done", Duration: 500 * time.Millisecond},
		"b": {ID: "b", Description: "task two", Status: "done", Duration: 700 * time.Millisecond},
		"c": {ID: "c", Description: "task three", Status: "failed", Err: nil},
		"d": {ID: "d", Description: "task four", Status: "skipped"},
	}
	deps := map[string][]string{
		"a": {},
		"b": {},
		"c": {"a", "b"},
		"d": {"c"},
	}

	out := renderPipelineDAG(results, deps, 120)

	t.Run("contains pipeline header", func(t *testing.T) {
		if !strings.Contains(out, "Pipeline") {
			t.Errorf("expected 'Pipeline' header, got: %s", out)
		}
	})

	t.Run("full mode shows all tasks", func(t *testing.T) {
		for _, desc := range []string{"task one", "task two", "task three", "task four"} {
			if !strings.Contains(out, desc) {
				t.Errorf("expected %q in output, got: %s", desc, out)
			}
		}
	})

	t.Run("full mode shows statuses", func(t *testing.T) {
		if !strings.Contains(out, "done") {
			t.Errorf("expected 'done' status, got: %s", out)
		}
		if !strings.Contains(out, "failed") {
			t.Errorf("expected 'failed' status, got: %s", out)
		}
		if !strings.Contains(out, "skipped") {
			t.Errorf("expected 'skipped' status, got: %s", out)
		}
	})

	t.Run("full mode shows legend", func(t *testing.T) {
		if !strings.Contains(out, "waiting") {
			t.Errorf("expected legend with 'waiting', got: %s", out)
		}
	})

	t.Run("full mode shows duration", func(t *testing.T) {
		if !strings.Contains(out, "0.5s") && !strings.Contains(out, "0.7s") {
			t.Errorf("expected durations in output, got: %s", out)
		}
	})

	t.Run("branching deps shown", func(t *testing.T) {
		// task three depends on a and b — both should appear near it
		if !strings.Contains(out, "a") || !strings.Contains(out, "b") {
			t.Errorf("expected dependency labels in full mode, got: %s", out)
		}
	})
}

func TestRenderPipelineDAG_EmptyResults(t *testing.T) {
	out := renderPipelineDAG(map[string]*tools.PipelineResultInfo{}, map[string][]string{}, 80)
	if !strings.Contains(out, "Pipeline") {
		t.Errorf("expected pipeline header even with empty results, got: %s", out)
	}
}

func TestRenderPipelineDAG_SmallWidth(t *testing.T) {
	results := map[string]*tools.PipelineResultInfo{
		"a": {ID: "a", Description: "step one", Status: "done"},
		"b": {ID: "b", Description: "step two", Status: "running"},
	}
	deps := map[string][]string{
		"a": {},
		"b": {"a"},
	}
	// Width below minimum should not panic.
	out := renderPipelineDAG(results, deps, 5)
	if out == "" {
		t.Error("expected non-empty output even for small width")
	}
}

func TestPipelineStatusIcon(t *testing.T) {
	tests := []struct {
		status string
		want   string
	}{
		{"done", "✓"},
		{"running", "●"},
		{"failed", "✗"},
		{"skipped", "⊘"},
		{"timed_out", "⧖"},
		{"canceled", "■"},
		{"pending", "○"},
		{"", "○"},
		{"unknown", "○"},
	}
	for _, tt := range tests {
		t.Run(tt.status, func(t *testing.T) {
			got := pipelineStatusIcon(tt.status, "")
			if got != tt.want {
				t.Errorf("pipelineStatusIcon(%q) = %q, want %q", tt.status, got, tt.want)
			}
		})
	}
}

// renderPipelineDAG renders without spinner animation.
func renderPipelineDAG(results map[string]*tools.PipelineResultInfo, deps map[string][]string, width int) string {
	return RenderPipelineDAGWithSpinner(results, deps, width, "")
}
