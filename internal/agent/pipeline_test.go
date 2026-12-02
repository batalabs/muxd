// Copyright (c) 2026 muxd.sh by Bata Labs
// SPDX-License-Identifier: MIT

package agent

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"
)

// ---------------------------------------------------------------------------
// Helpers
// ---------------------------------------------------------------------------

// makeSpawn returns a SpawnFunc that records call order and returns canned
// outputs. If the output value is an error string prefixed with "ERR:", the
// spawn function returns that error.
func makeSpawn(outputs map[string]string, order *[]string, mu *sync.Mutex) SpawnFunc {
	return func(_ context.Context, description, prompt string, _ func(string)) (string, error) {
		mu.Lock()
		*order = append(*order, description)
		out := outputs[description]
		mu.Unlock()
		if strings.HasPrefix(out, "ERR:") {
			return "", errors.New(strings.TrimPrefix(out, "ERR:"))
		}
		return out, nil
	}
}

// ---------------------------------------------------------------------------
// TestValidatePipeline
// ---------------------------------------------------------------------------

func TestValidatePipeline(t *testing.T) {
	noop := func(map[string]*PipelineResult, map[string][]string) {}

	base := []PipelineTask{
		{ID: "a", Description: "Task A", Prompt: "do a"},
		{ID: "b", Description: "Task B", Prompt: "do b"},
	}

	tests := []struct {
		name    string
		tasks   []PipelineTask
		wantErr string
	}{
		{
			name:    "valid two tasks no deps",
			tasks:   base,
			wantErr: "",
		},
		{
			name: "valid three tasks with dep",
			tasks: []PipelineTask{
				{ID: "a", Description: "A", Prompt: "p"},
				{ID: "b", Description: "B", Prompt: "p"},
				{ID: "c", Description: "C", Prompt: "p", DependsOn: []string{"a", "b"}},
			},
			wantErr: "",
		},
		{
			name:    "too few tasks",
			tasks:   []PipelineTask{{ID: "a", Description: "A", Prompt: "p"}},
			wantErr: "at least 2 tasks",
		},
		{
			name: "too many tasks",
			tasks: func() []PipelineTask {
				ts := make([]PipelineTask, 9)
				for i := range ts {
					ts[i] = PipelineTask{ID: fmt.Sprintf("t%d", i), Description: fmt.Sprintf("T%d", i), Prompt: "p"}
				}
				return ts
			}(),
			wantErr: "maximum 8 tasks",
		},
		{
			name: "duplicate IDs",
			tasks: []PipelineTask{
				{ID: "a", Description: "A", Prompt: "p"},
				{ID: "a", Description: "A2", Prompt: "p"},
			},
			wantErr: "duplicate task ID",
		},
		{
			name: "unknown dependency",
			tasks: []PipelineTask{
				{ID: "a", Description: "A", Prompt: "p"},
				{ID: "b", Description: "B", Prompt: "p", DependsOn: []string{"z"}},
			},
			wantErr: "unknown dependency",
		},
		{
			name: "direct cycle",
			tasks: []PipelineTask{
				{ID: "a", Description: "A", Prompt: "p", DependsOn: []string{"b"}},
				{ID: "b", Description: "B", Prompt: "p", DependsOn: []string{"a"}},
			},
			wantErr: "cycle",
		},
		{
			name: "indirect cycle",
			tasks: []PipelineTask{
				{ID: "a", Description: "A", Prompt: "p", DependsOn: []string{"c"}},
				{ID: "b", Description: "B", Prompt: "p", DependsOn: []string{"a"}},
				{ID: "c", Description: "C", Prompt: "p", DependsOn: []string{"b"}},
			},
			wantErr: "cycle",
		},
		{
			name: "depth too deep — 5 layers",
			tasks: []PipelineTask{
				{ID: "a", Description: "A", Prompt: "p"},
				{ID: "b", Description: "B", Prompt: "p", DependsOn: []string{"a"}},
				{ID: "c", Description: "C", Prompt: "p", DependsOn: []string{"b"}},
				{ID: "d", Description: "D", Prompt: "p", DependsOn: []string{"c"}},
				{ID: "e", Description: "E", Prompt: "p", DependsOn: []string{"d"}},
			},
			wantErr: "maximum depth",
		},
		{
			name: "depth 4 is valid",
			tasks: []PipelineTask{
				{ID: "a", Description: "A", Prompt: "p"},
				{ID: "b", Description: "B", Prompt: "p", DependsOn: []string{"a"}},
				{ID: "c", Description: "C", Prompt: "p", DependsOn: []string{"b"}},
				{ID: "d", Description: "D", Prompt: "p", DependsOn: []string{"c"}},
			},
			wantErr: "",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			_, err := NewPipeline(tc.tasks, noop)
			if tc.wantErr == "" {
				if err != nil {
					t.Fatalf("unexpected error: %v", err)
				}
			} else {
				if err == nil {
					t.Fatalf("expected error containing %q, got nil", tc.wantErr)
				}
				if !strings.Contains(err.Error(), tc.wantErr) {
					t.Fatalf("expected error %q to contain %q", err.Error(), tc.wantErr)
				}
			}
		})
	}
}

// ---------------------------------------------------------------------------
// TestPipelineRun_independent
// ---------------------------------------------------------------------------

func TestPipelineRun_independent(t *testing.T) {
	tasks := []PipelineTask{
		{ID: "a", Description: "Task A", Prompt: "do a"},
		{ID: "b", Description: "Task B", Prompt: "do b"},
	}

	var mu sync.Mutex
	var order []string
	outputs := map[string]string{
		"Task A": "output-a",
		"Task B": "output-b",
	}
	spawn := makeSpawn(outputs, &order, &mu)

	p, err := NewPipeline(tasks, nil)
	if err != nil {
		t.Fatalf("NewPipeline: %v", err)
	}

	results, err := p.Run(context.Background(), spawn)
	if err != nil {
		t.Fatalf("Run: %v", err)
	}

	for _, id := range []string{"a", "b"} {
		r, ok := results[id]
		if !ok {
			t.Fatalf("missing result for %q", id)
		}
		if r.Status != "done" {
			t.Errorf("task %q status = %q, want %q", id, r.Status, "done")
		}
	}

	if results["a"].Output != "output-a" {
		t.Errorf("task a output = %q, want %q", results["a"].Output, "output-a")
	}
	if results["b"].Output != "output-b" {
		t.Errorf("task b output = %q, want %q", results["b"].Output, "output-b")
	}
}

// ---------------------------------------------------------------------------
// TestPipelineRun_linearChain
// ---------------------------------------------------------------------------

func TestPipelineRun_linearChain(t *testing.T) {
	tasks := []PipelineTask{
		{ID: "a", Description: "Task A", Prompt: "do a"},
		{ID: "b", Description: "Task B", Prompt: "do b", DependsOn: []string{"a"}},
	}

	var mu sync.Mutex
	var order []string
	outputs := map[string]string{
		"Task A": "output-a",
		"Task B": "output-b",
	}
	spawn := makeSpawn(outputs, &order, &mu)

	p, err := NewPipeline(tasks, nil)
	if err != nil {
		t.Fatalf("NewPipeline: %v", err)
	}

	results, err := p.Run(context.Background(), spawn)
	if err != nil {
		t.Fatalf("Run: %v", err)
	}

	if len(order) != 2 {
		t.Fatalf("expected 2 spawn calls, got %d: %v", len(order), order)
	}
	if order[0] != "Task A" {
		t.Errorf("first spawn call = %q, want %q", order[0], "Task A")
	}
	if order[1] != "Task B" {
		t.Errorf("second spawn call = %q, want %q", order[1], "Task B")
	}

	for _, id := range []string{"a", "b"} {
		if results[id].Status != "done" {
			t.Errorf("task %q status = %q, want done", id, results[id].Status)
		}
	}
}

// ---------------------------------------------------------------------------
// TestPipelineRun_dependencyInjection
// ---------------------------------------------------------------------------

func TestPipelineRun_dependencyInjection(t *testing.T) {
	const aOutput = "result from A"
	const aDesc = "Task A"
	const bPrompt = "do b"

	tasks := []PipelineTask{
		{ID: "a", Description: aDesc, Prompt: "do a"},
		{ID: "b", Description: "Task B", Prompt: bPrompt, DependsOn: []string{"a"}},
	}

	var capturedPrompt string
	spawn := func(_ context.Context, description, prompt string, _ func(string)) (string, error) {
		if description == "Task B" {
			capturedPrompt = prompt
		}
		if description == aDesc {
			return aOutput, nil
		}
		return "output-b", nil
	}

	p, err := NewPipeline(tasks, nil)
	if err != nil {
		t.Fatalf("NewPipeline: %v", err)
	}

	_, err = p.Run(context.Background(), spawn)
	if err != nil {
		t.Fatalf("Run: %v", err)
	}

	if !strings.Contains(capturedPrompt, aOutput) {
		t.Errorf("task B prompt should contain A's output %q, got: %q", aOutput, capturedPrompt)
	}
	if !strings.Contains(capturedPrompt, aDesc) {
		t.Errorf("task B prompt should contain A's description %q, got: %q", aDesc, capturedPrompt)
	}
	if !strings.Contains(capturedPrompt, bPrompt) {
		t.Errorf("task B prompt should contain original prompt %q, got: %q", bPrompt, capturedPrompt)
	}
}

// ---------------------------------------------------------------------------
// TestPipelineRun_failureSkipsDependents
// ---------------------------------------------------------------------------

func TestPipelineRun_failureSkipsDependents(t *testing.T) {
	tasks := []PipelineTask{
		{ID: "a", Description: "Task A", Prompt: "do a"},
		{ID: "b", Description: "Task B", Prompt: "do b", DependsOn: []string{"a"}},
	}

	spawn := func(_ context.Context, description, prompt string, _ func(string)) (string, error) {
		if description == "Task A" {
			return "", errors.New("task A failed")
		}
		return "output-b", nil
	}

	p, err := NewPipeline(tasks, nil)
	if err != nil {
		t.Fatalf("NewPipeline: %v", err)
	}

	results, err := p.Run(context.Background(), spawn)
	if err == nil {
		t.Fatal("Run: expected error, got nil")
	}

	if results["a"].Status != "failed" {
		t.Errorf("task a status = %q, want failed", results["a"].Status)
	}
	if results["b"].Status != "skipped" {
		t.Errorf("task b status = %q, want skipped", results["b"].Status)
	}
}

// ---------------------------------------------------------------------------
// TestPipelineRun_diamond
// ---------------------------------------------------------------------------

func TestPipelineRun_diamond(t *testing.T) {
	// A and B run in parallel; C waits for both.
	tasks := []PipelineTask{
		{ID: "a", Description: "Task A", Prompt: "do a"},
		{ID: "b", Description: "Task B", Prompt: "do b"},
		{ID: "c", Description: "Task C", Prompt: "do c", DependsOn: []string{"a", "b"}},
	}

	var mu sync.Mutex
	maxParallel := 0
	running := 0

	spawn := func(_ context.Context, description, prompt string, _ func(string)) (string, error) {
		mu.Lock()
		running++
		if running > maxParallel {
			maxParallel = running
		}
		mu.Unlock()

		// Simulate work so both A and B are in-flight simultaneously
		time.Sleep(20 * time.Millisecond)

		mu.Lock()
		running--
		mu.Unlock()

		return "output-" + description, nil
	}

	p, err := NewPipeline(tasks, nil)
	if err != nil {
		t.Fatalf("NewPipeline: %v", err)
	}

	results, err := p.Run(context.Background(), spawn)
	if err != nil {
		t.Fatalf("Run: %v", err)
	}

	// A and B must have run concurrently (maxParallel == 2)
	if maxParallel < 2 {
		t.Errorf("expected A and B to run in parallel, maxParallel = %d", maxParallel)
	}

	// C must have run after both A and B
	if results["c"].Status != "done" {
		t.Errorf("task c status = %q, want done", results["c"].Status)
	}

	// C's prompt must contain both A's and B's outputs
	cPrompt := ""
	spawnForPrompt := func(_ context.Context, description, prompt string, _ func(string)) (string, error) {
		if description == "Task C" {
			cPrompt = prompt
		}
		return "out", nil
	}

	p2, _ := NewPipeline(tasks, nil)
	_, _ = p2.Run(context.Background(), spawnForPrompt)

	if !strings.Contains(cPrompt, "Task A") {
		t.Errorf("C's prompt should reference Task A, got: %q", cPrompt)
	}
	if !strings.Contains(cPrompt, "Task B") {
		t.Errorf("C's prompt should reference Task B, got: %q", cPrompt)
	}
}
