// Copyright (c) 2026 muxd.sh by Bata Labs
// SPDX-License-Identifier: MIT

package daemon

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/batalabs/muxd/internal/agent"
	"github.com/batalabs/muxd/internal/domain"
	"github.com/batalabs/muxd/internal/provider"
	"github.com/batalabs/muxd/internal/store"
)

// pipelineProvider drives a parallel tool run. The parent's first call asks
// for the parallel tool with the given task prompts; a sub-agent whose
// prompt starts with "slow" never answers until its context ends, any other
// answers at once; the parent's call after the tool result echoes the
// result; "status" gets "second answer".
type pipelineProvider struct {
	prompts  []string
	inFlight atomic.Int32 // slow sub-agent calls not yet returned
	slowSeen chan struct{}
	once     sync.Once
}

func (p *pipelineProvider) Name() string { return "stub-pipeline" }
func (p *pipelineProvider) FetchModels(string) ([]domain.APIModelInfo, error) {
	return nil, nil
}

func (p *pipelineProvider) StreamMessage(ctx context.Context, _, _ string, history []domain.TranscriptMessage, _ []provider.ToolSpec, _ string,
	cb provider.StreamCallbacks) ([]domain.ContentBlock, string, provider.Usage, error) {
	last := history[len(history)-1]
	text := func(s string) ([]domain.ContentBlock, string, provider.Usage, error) {
		if cb.OnText != nil {
			cb.OnText(s)
		}
		return []domain.ContentBlock{{Type: "text", Text: s}}, "end_turn", provider.Usage{InputTokens: 1, OutputTokens: 1}, nil
	}
	for _, b := range last.Blocks {
		if b.Type == "tool_result" {
			return text("parent saw: " + b.ToolResult)
		}
	}
	switch {
	case last.Content == "run pipeline":
		tasks := make([]any, len(p.prompts))
		for i, prompt := range p.prompts {
			tasks[i] = map[string]any{"id": prompt, "description": prompt, "prompt": prompt}
		}
		return []domain.ContentBlock{{Type: "tool_use", ToolUseID: "pipe-1", ToolName: "parallel",
			ToolInput: map[string]any{"tasks": tasks}}}, "tool_use", provider.Usage{}, nil
	case strings.HasPrefix(last.Content, "slow"):
		p.inFlight.Add(1)
		defer p.inFlight.Add(-1)
		p.once.Do(func() { close(p.slowSeen) })
		<-ctx.Done()
		return nil, "", provider.Usage{}, ctx.Err()
	case last.Content == "status":
		return text("second answer")
	}
	return text(last.Content + "-output")
}

// pipelineServer starts a worker whose agents use prov and the given
// pipeline limits, and returns a client for a new session.
func pipelineServer(t *testing.T, prov provider.Provider, taskLimit time.Duration) (*DaemonClient, string, string) {
	t.Helper()
	srv, st := newTestServer(t)
	srv.SetAgentFactory(func(apiKey, modelID, modelLabel string, s *store.Store, sess *domain.Session, _ provider.Provider) *agent.Service {
		ag := agent.NewService(apiKey, modelID, modelLabel, s, sess, prov)
		ag.SetPipelineLimits(taskLimit, time.Minute)
		return ag
	})
	mux := http.NewServeMux()
	srv.registerRoutes(mux)
	web := httptest.NewServer(mux)
	t.Cleanup(web.Close)
	client := &DaemonClient{baseURL: web.URL, httpClient: &http.Client{Timeout: 30 * time.Second}}
	client.SetAuthToken(srv.AuthToken())
	sess, err := st.CreateSession(t.TempDir(), "model-a")
	if err != nil {
		t.Fatal(err)
	}
	return client, web.URL, sess.ID
}

// TestPipelineTimeoutOverSSE runs the parallel tool through the worker's
// HTTP API: the task that never answers is reported as timed out, the
// others' outputs reach the parent model, and the terminal receives
// per-task progress as pipeline_progress events.
func TestPipelineTimeoutOverSSE(t *testing.T) {
	prov := &pipelineProvider{prompts: []string{"fast-a", "fast-b", "slow-c"}, slowSeen: make(chan struct{})}
	client, _, sessionID := pipelineServer(t, prov, 400*time.Millisecond)

	var mu sync.Mutex
	var progress []SSEEvent
	var answer, toolResult strings.Builder
	stillRunning := int32(-1) // slow sub-agent calls running when the tool returned
	err := client.Submit(sessionID, "run pipeline", nil, "", func(ev SSEEvent) {
		mu.Lock()
		defer mu.Unlock()
		switch ev.Type {
		case "pipeline_progress":
			progress = append(progress, ev)
		case "delta":
			answer.WriteString(ev.DeltaText)
		case "tool_done":
			toolResult.WriteString(ev.ToolResult)
			stillRunning = prov.inFlight.Load()
		}
	})
	if err != nil {
		t.Fatalf("submit: %v", err)
	}
	mu.Lock()
	defer mu.Unlock()

	if len(progress) == 0 {
		t.Fatal("no pipeline_progress events reached the client")
	}
	sawRunning := false
	for _, ev := range progress {
		for _, task := range ev.Pipeline {
			if task.ID == "slow-c" && task.Status == "running" {
				sawRunning = true
			}
		}
	}
	if !sawRunning {
		t.Error("no progress event showed the slow task running")
	}
	final := map[string]string{}
	for _, task := range progress[len(progress)-1].Pipeline {
		final[task.ID] = task.Status
	}
	want := map[string]string{"fast-a": "done", "fast-b": "done", "slow-c": "timed_out"}
	for id, status := range want {
		if final[id] != status {
			t.Errorf("final progress for %s = %q, want %q (all: %v)", id, final[id], status, final)
		}
	}
	for _, want := range []string{"fast-a-output", "fast-b-output", "timed_out", "2 of 3 tasks done"} {
		if !strings.Contains(toolResult.String(), want) {
			t.Errorf("parallel tool result lacks %q:\n%s", want, toolResult.String())
		}
	}
	if !strings.Contains(answer.String(), "fast-a-output") {
		t.Errorf("parent model did not receive the finished outputs; streamed %q", answer.String())
	}
	if stillRunning != 0 {
		t.Errorf("%d timed-out sub-agent model calls still running when the tool returned", stillRunning)
	}
}

// TestPipelineCancelStopsSubAgents presses Esc while every sub-agent is
// waiting on the model: the cancel stops them all within the worker's
// cancel wait, and the next message runs.
func TestPipelineCancelStopsSubAgents(t *testing.T) {
	prov := &pipelineProvider{prompts: []string{"slow-a", "slow-b", "slow-c"}, slowSeen: make(chan struct{})}
	client, base, sessionID := pipelineServer(t, prov, time.Minute)

	first := make(chan error, 1)
	go func() { first <- client.Submit(sessionID, "run pipeline", nil, "", func(SSEEvent) {}) }()
	select {
	case <-prov.slowSeen:
	case <-time.After(10 * time.Second):
		t.Fatal("no sub-agent reached the model")
	}

	start := time.Now()
	if status := cancelStatus(t, client, base, client.authToken, sessionID); status != "canceled" {
		t.Fatalf("cancel status = %q after %s, want canceled (turn stopped within the wait)", status, time.Since(start))
	}
	if n := prov.inFlight.Load(); n != 0 {
		t.Fatalf("%d sub-agent model calls still running after cancel", n)
	}

	var answer strings.Builder
	if err := client.Submit(sessionID, "status", nil, "", func(ev SSEEvent) { answer.WriteString(ev.DeltaText) }); err != nil {
		t.Fatalf("the message after cancel failed: %v", err)
	}
	if !strings.Contains(answer.String(), "second answer") {
		t.Fatalf("the message after cancel did not run; streamed %q", answer.String())
	}
	select {
	case <-first:
	case <-time.After(10 * time.Second):
		t.Fatal("the canceled submit never returned")
	}
}
