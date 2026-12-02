// Copyright (c) 2026 muxd.sh by Bata Labs
// SPDX-License-Identifier: MIT

package tools_test

import (
	"strings"
	"testing"

	"github.com/batalabs/muxd/internal/tools"
)

func TestThinkTool(t *testing.T) {
	tool, ok := tools.FindTool("think")
	if !ok {
		t.Fatal("think tool not registered")
	}

	tests := []struct {
		name    string
		input   map[string]any
		wantOut string
		wantErr string
	}{
		{
			name:    "returns thought content",
			input:   map[string]any{"thought": "I should read the file before editing it."},
			wantOut: "I should read the file before editing it.",
		},
		{
			name:    "missing thought returns error",
			input:   map[string]any{},
			wantErr: "thought",
		},
		{
			name:    "empty thought returns error",
			input:   map[string]any{"thought": ""},
			wantErr: "thought",
		},
		{
			name:    "whitespace-only thought returns error",
			input:   map[string]any{"thought": "   "},
			wantErr: "thought",
		},
		{
			name:    "multiline thought preserved",
			input:   map[string]any{"thought": "Step 1: check\nStep 2: act"},
			wantOut: "Step 1: check\nStep 2: act",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			out, err := tool.Execute(tt.input, nil)
			if tt.wantErr != "" {
				if err == nil {
					t.Fatalf("expected error containing %q, got output: %s", tt.wantErr, out)
				}
				if !strings.Contains(err.Error(), tt.wantErr) {
					t.Errorf("error %q should contain %q", err.Error(), tt.wantErr)
				}
				return
			}
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if out != tt.wantOut {
				t.Errorf("output: want %q, got %q", tt.wantOut, out)
			}
		})
	}
}
