// Copyright (c) 2026 muxd.sh by Bata Labs
// SPDX-License-Identifier: MIT

package daemon

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/batalabs/muxd/internal/agent"
)

func TestBroadcastEventFor_PipelineProgress(t *testing.T) {
	be, ok := broadcastEventFor(agent.Event{Kind: agent.EventPipelineProgress, Pipeline: []agent.PipelineTaskStatus{
		{ID: "a", Description: "scan", Status: "running", Activity: "Reading a.go", Elapsed: 1500 * time.Millisecond},
		{ID: "b", Description: "fix", Status: "timed_out", Error: "task did not finish", DependsOn: []string{"a"}},
	}})
	if !ok || be.Type != "pipeline_progress" {
		t.Fatalf("event = %+v, %v; want a pipeline_progress event", be, ok)
	}
	encoded, err := json.Marshal(be.Data)
	if err != nil {
		t.Fatal(err)
	}
	evt := ParseSSEEvent("pipeline_progress", string(encoded))
	if len(evt.Pipeline) != 2 {
		t.Fatalf("round trip = %+v", evt)
	}
	a, b := evt.Pipeline[0], evt.Pipeline[1]
	if a.ElapsedMs != 1500 || a.Activity != "Reading a.go" || a.Status != "running" {
		t.Errorf("task a = %+v", a)
	}
	if b.Status != "timed_out" || b.Error != "task did not finish" || len(b.DependsOn) != 1 {
		t.Errorf("task b = %+v", b)
	}
}
