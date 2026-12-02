// Copyright (c) 2026 muxd.sh by Bata Labs
// SPDX-License-Identifier: MIT

package sse

import (
	"strings"
	"testing"
)

func TestParseStream_PipelineProgress(t *testing.T) {
	tests := []struct {
		name      string
		data      string
		wantTasks int
		wantType  string
	}{
		{
			name:      "tasks with states, elapsed time and activity",
			data:      `{"tasks":[{"id":"a","description":"scan","status":"running","activity":"Reading a.go","elapsed_ms":1500},{"id":"b","description":"fix","status":"timed_out","elapsed_ms":600000,"error":"task did not finish","depends_on":["a"]}]}`,
			wantTasks: 2,
			wantType:  "pipeline_progress",
		},
		{"no tasks", `{"tasks":[]}`, 0, "pipeline_progress"},
		{"malformed tasks are dropped", `{"tasks":"oops"}`, 0, ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var got []Event
			stream := "event: pipeline_progress\ndata: " + tt.data + "\n\n"
			if err := ParseStream(strings.NewReader(stream), func(evt Event) { got = append(got, evt) }); err != nil {
				t.Fatal(err)
			}
			if tt.wantType == "" {
				if len(got) != 0 {
					t.Fatalf("got %+v, want the event dropped", got)
				}
				return
			}
			if len(got) != 1 || got[0].Type != tt.wantType || len(got[0].Pipeline) != tt.wantTasks {
				t.Fatalf("got %+v, want one %s event with %d tasks", got, tt.wantType, tt.wantTasks)
			}
			if tt.wantTasks == 2 {
				a, b := got[0].Pipeline[0], got[0].Pipeline[1]
				if a.Activity != "Reading a.go" || a.ElapsedMs != 1500 || a.Status != "running" {
					t.Errorf("task a = %+v", a)
				}
				if b.Status != "timed_out" || b.Error == "" || len(b.DependsOn) != 1 {
					t.Errorf("task b = %+v", b)
				}
			}
		})
	}
}
