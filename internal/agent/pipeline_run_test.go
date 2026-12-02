// Copyright (c) 2026 muxd.sh by Bata Labs
// SPDX-License-Identifier: MIT

package agent

import (
	"context"
	"errors"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/batalabs/muxd/internal/domain"
	"github.com/batalabs/muxd/internal/provider"
)

// limitedPipeline builds a pipeline with short limits for tests.
func limitedPipeline(t *testing.T, tasks []PipelineTask, task, total time.Duration, onProgress ProgressFunc) *Pipeline {
	t.Helper()
	p, err := NewPipeline(tasks, onProgress)
	if err != nil {
		t.Fatalf("NewPipeline: %v", err)
	}
	p.SetLimits(task, total)
	p.stopGrace = 100 * time.Millisecond
	return p
}

// blockUntilDone is a sub-agent that never answers but stops when told to.
func blockUntilDone(ctx context.Context, onActivity func(string)) (string, error) {
	onActivity("waiting on the model")
	<-ctx.Done()
	return "partial", nil
}

func TestPipelineRun_limits(t *testing.T) {
	never := make(chan struct{})
	t.Cleanup(func() { close(never) })
	tests := []struct {
		name       string
		task       time.Duration
		total      time.Duration
		cancelAt   time.Duration // 0 = never cancel the parent context
		slow       SpawnFunc
		wantSlow   string
		wantDep    string
		wantErr    string
		maxRunTime time.Duration
	}{
		{
			name:  "slow task times out and the others finish",
			task:  150 * time.Millisecond,
			total: 5 * time.Second,
			slow: func(ctx context.Context, _, _ string, onActivity func(string)) (string, error) {
				return blockUntilDone(ctx, onActivity)
			},
			wantSlow: taskTimedOut, wantDep: taskSkipped, wantErr: "time limit", maxRunTime: 2 * time.Second,
		},
		{
			name:  "a sub-agent that ignores its context is reported after the grace",
			task:  150 * time.Millisecond,
			total: 5 * time.Second,
			slow: func(context.Context, string, string, func(string)) (string, error) {
				<-never
				return "", nil
			},
			wantSlow: taskTimedOut, wantDep: taskSkipped, wantErr: "time limit", maxRunTime: 2 * time.Second,
		},
		{
			name:  "the overall limit stops running tasks",
			task:  5 * time.Second,
			total: 200 * time.Millisecond,
			slow: func(ctx context.Context, _, _ string, onActivity func(string)) (string, error) {
				return blockUntilDone(ctx, onActivity)
			},
			wantSlow: taskTimedOut, wantDep: taskSkipped, wantErr: "pipeline did not finish", maxRunTime: 2 * time.Second,
		},
		{
			name:     "canceling the turn stops running tasks",
			task:     5 * time.Second,
			total:    5 * time.Second,
			cancelAt: 100 * time.Millisecond,
			slow: func(ctx context.Context, _, _ string, onActivity func(string)) (string, error) {
				return blockUntilDone(ctx, onActivity)
			},
			wantSlow: taskCanceled, wantDep: taskSkipped, wantErr: context.Canceled.Error(), maxRunTime: 2 * time.Second,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			tasks := []PipelineTask{
				{ID: "a", Description: "fast one", Prompt: "a"},
				{ID: "b", Description: "fast two", Prompt: "b"},
				{ID: "c", Description: "slow", Prompt: "c"},
				{ID: "d", Description: "after slow", Prompt: "d", DependsOn: []string{"c"}},
			}
			p := limitedPipeline(t, tasks, tt.task, tt.total, nil)
			spawn := func(ctx context.Context, desc, prompt string, onActivity func(string)) (string, error) {
				if desc == "slow" {
					return tt.slow(ctx, desc, prompt, onActivity)
				}
				return "output of " + desc, nil
			}
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			if tt.cancelAt > 0 {
				time.AfterFunc(tt.cancelAt, cancel)
			}

			start := time.Now()
			results, err := p.Run(ctx, spawn)
			if took := time.Since(start); took > tt.maxRunTime {
				t.Fatalf("Run took %s, want under %s", took, tt.maxRunTime)
			}
			if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
				t.Fatalf("Run error = %v, want it to mention %q", err, tt.wantErr)
			}
			for _, id := range []string{"a", "b"} {
				if r := results[id]; r.Status != taskDone || r.Output != "output of "+r.Description {
					t.Errorf("task %s = %s %q, want done with its output", id, r.Status, r.Output)
				}
			}
			if got := results["c"].Status; got != tt.wantSlow {
				t.Errorf("slow task status = %q, want %q", got, tt.wantSlow)
			}
			if results["c"].Err == nil {
				t.Error("slow task has no error explaining why it stopped")
			}
			if got := results["d"].Status; got != tt.wantDep {
				t.Errorf("dependent status = %q, want %q", got, tt.wantDep)
			}
		})
	}
}

func TestPipelineRun_failureSkipsOnlyDependents(t *testing.T) {
	tasks := []PipelineTask{
		{ID: "a", Description: "breaks", Prompt: "a"},
		{ID: "b", Description: "after break", Prompt: "b", DependsOn: []string{"a"}},
		{ID: "c", Description: "after after", Prompt: "c", DependsOn: []string{"b"}},
		{ID: "d", Description: "independent", Prompt: "d"},
	}
	p := limitedPipeline(t, tasks, time.Second, time.Second, nil)
	results, err := p.Run(context.Background(), func(_ context.Context, desc, _ string, _ func(string)) (string, error) {
		if desc == "breaks" {
			return "", errors.New("boom")
		}
		time.Sleep(20 * time.Millisecond)
		return "ok", nil
	})
	if err == nil || !strings.Contains(err.Error(), "boom") {
		t.Fatalf("Run error = %v, want the failure", err)
	}
	want := map[string]string{"a": taskFailed, "b": taskSkipped, "c": taskSkipped, "d": taskDone}
	for id, status := range want {
		if results[id].Status != status {
			t.Errorf("task %s = %q, want %q", id, results[id].Status, status)
		}
	}
}

// progressLog records progress snapshots and fails the test if one arrives
// after Run returned.
type progressLog struct {
	mu        sync.Mutex
	snapshots []map[string]*PipelineResult
	returned  atomic.Bool
	late      atomic.Int32
}

func (l *progressLog) record(results map[string]*PipelineResult, _ map[string][]string) {
	if l.returned.Load() {
		l.late.Add(1)
	}
	l.mu.Lock()
	l.snapshots = append(l.snapshots, results)
	l.mu.Unlock()
}

func TestPipelineRun_progress(t *testing.T) {
	log := &progressLog{}
	tasks := []PipelineTask{
		{ID: "a", Description: "quick", Prompt: "a"},
		{ID: "b", Description: "stuck", Prompt: "b"},
	}
	p := limitedPipeline(t, tasks, 300*time.Millisecond, time.Second, log.record)
	p.heartbeat = 50 * time.Millisecond
	release := make(chan struct{})
	activity := make(chan func(string), 1)
	results, _ := p.Run(context.Background(), func(ctx context.Context, desc, _ string, onActivity func(string)) (string, error) {
		if desc == "quick" {
			onActivity("Reading a.go")
			time.Sleep(150 * time.Millisecond) // past a heartbeat, which carries throttled activity
			return "done", nil
		}
		activity <- onActivity
		<-release // ignores ctx, so it outlives Run
		return "", nil
	})
	log.returned.Store(true)
	(<-activity)("Reading late.go")
	p.emitProgress()
	close(release)
	time.Sleep(50 * time.Millisecond)

	if n := log.late.Load(); n != 0 {
		t.Errorf("%d progress snapshots arrived after Run returned", n)
	}
	log.mu.Lock()
	defer log.mu.Unlock()
	var sawRunningElapsed, sawActivity bool
	for _, snap := range log.snapshots {
		if r := snap["b"]; r.Status == taskRunning && r.Duration > 0 {
			sawRunningElapsed = true
		}
		if snap["a"].Activity == "Reading a.go" {
			sawActivity = true
		}
	}
	if !sawRunningElapsed {
		t.Error("no snapshot showed the running task's elapsed time")
	}
	if !sawActivity {
		t.Error("no snapshot showed the sub-agent's activity")
	}
	last := log.snapshots[len(log.snapshots)-1]
	if last["a"].Status != taskDone || last["b"].Status != taskTimedOut {
		t.Errorf("final snapshot = a:%s b:%s, want done and timed_out", last["a"].Status, last["b"].Status)
	}
	if results["b"].Status != taskTimedOut {
		t.Errorf("result b = %s, want timed_out", results["b"].Status)
	}
}

// grantRecorder is a provider that records whether each call carried the
// turn's hosted execution grant.
type grantRecorder struct {
	calls, withGrant atomic.Int32
}

func (p *grantRecorder) Name() string { return "grant-recorder" }
func (p *grantRecorder) FetchModels(string) ([]domain.APIModelInfo, error) {
	return nil, nil
}
func (p *grantRecorder) StreamMessage(ctx context.Context, _, _ string, _ []domain.TranscriptMessage, _ []provider.ToolSpec, _ string,
	cb provider.StreamCallbacks) ([]domain.ContentBlock, string, provider.Usage, error) {
	p.calls.Add(1)
	if turn, ok := provider.HostedExecutionFrom(ctx); ok && turn.Grant == "turn-grant" {
		p.withGrant.Add(1)
	}
	cb.OnText("sub-agent answer")
	return []domain.ContentBlock{{Type: "text", Text: "sub-agent answer"}}, "end_turn", provider.Usage{}, nil
}

func TestSpawnSubAgentWithActivity_inheritsTurnGrant(t *testing.T) {
	prov := &grantRecorder{}
	parent := NewService("", "hub:model", "hub:model", nil, nil, prov)
	ctx := provider.WithHostedExecution(context.Background(), "session-1", "turn-grant")
	out, err := parent.spawnSubAgentWithActivity(ctx, "task", "do it", nil)
	if err != nil || !strings.Contains(out, "sub-agent answer") {
		t.Fatalf("sub-agent = %q, %v", out, err)
	}
	if prov.calls.Load() == 0 || prov.withGrant.Load() != prov.calls.Load() {
		t.Fatalf("%d of %d sub-agent model calls carried the turn's grant", prov.withGrant.Load(), prov.calls.Load())
	}
}
