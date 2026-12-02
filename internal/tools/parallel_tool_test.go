// Copyright (c) 2026 muxd.sh by Bata Labs
// SPDX-License-Identifier: MIT

package tools

import (
	"context"
	"errors"
	"strings"
	"testing"
	"unicode/utf8"
)

func TestParallelTool_ReportsPartialResults(t *testing.T) {
	input := map[string]any{"tasks": []any{
		map[string]any{"id": "a", "description": "scan", "prompt": "scan"},
		map[string]any{"id": "b", "description": "slow", "prompt": "slow"},
		map[string]any{"id": "c", "description": "after slow", "prompt": "c", "depends_on": []any{"b"}},
	}}
	results := map[string]*PipelineResultInfo{
		"a": {ID: "a", Status: "done", Output: "scan output"},
		"b": {ID: "b", Status: "timed_out", Err: errors.New("task did not finish within its 10m0s time limit")},
		"c": {ID: "c", Status: "skipped"},
	}
	var sawProgress bool
	tests := []struct {
		name     string
		ctx      func() context.Context
		wantErr  bool
		wantText []string
	}{
		{
			name:     "finished output and failures return to the parent",
			ctx:      context.Background,
			wantText: []string{"1 of 3 tasks done", "scan output", "[timed_out]", "10m0s time limit", "Not started"},
		},
		{
			name: "a canceled turn is an error that keeps the results",
			ctx: func() context.Context {
				ctx, cancel := context.WithCancel(context.Background())
				cancel()
				return ctx
			},
			wantErr:  true,
			wantText: []string{"pipeline canceled", "scan output"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			tc := &ToolContext{
				Ctx: tt.ctx(),
				RunPipeline: func(_ context.Context, tasks []PipelineTaskInput, onProgress func(map[string]*PipelineResultInfo, map[string][]string)) (map[string]*PipelineResultInfo, error) {
					if len(tasks) != 3 || tasks[2].DependsOn[0] != "b" {
						t.Errorf("tasks = %+v", tasks)
					}
					onProgress(results, nil)
					return results, errors.New(`task "b": timed out`)
				},
				PipelineProgress: func(map[string]*PipelineResultInfo, map[string][]string) { sawProgress = true },
			}
			out, err := parallelToolDef().Execute(input, tc)
			if (err != nil) != tt.wantErr {
				t.Fatalf("err = %v, wantErr %v", err, tt.wantErr)
			}
			text := out
			if err != nil {
				text = err.Error()
			}
			for _, want := range tt.wantText {
				if !strings.Contains(text, want) {
					t.Errorf("result lacks %q:\n%s", want, text)
				}
			}
			if !sawProgress {
				t.Error("progress did not reach the turn's PipelineProgress callback")
			}
		})
	}
}

func TestTruncateTaskOutput(t *testing.T) {
	tests := []struct {
		name    string
		in      string
		wantCut bool
	}{
		{"short output is kept", "hello", false},
		{"long ASCII output is cut", strings.Repeat("a", maxTaskOutput+10), true},
		{"a multi-byte character is not split", strings.Repeat("a", maxTaskOutput-1) + "é" + strings.Repeat("b", 10), true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := truncateTaskOutput(tt.in)
			if cut := strings.HasSuffix(got, "(task output truncated)"); cut != tt.wantCut {
				t.Fatalf("truncated = %v, want %v", cut, tt.wantCut)
			}
			if !utf8.ValidString(got) {
				t.Fatal("truncation split a UTF-8 character")
			}
		})
	}
}
