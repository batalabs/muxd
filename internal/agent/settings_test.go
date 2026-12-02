// Copyright (c) 2026 muxd.sh by Bata Labs
// SPDX-License-Identifier: MIT

package agent

import (
	"testing"
)

func TestService_SetBraveAPIKey(t *testing.T) {
	svc := &Service{}
	svc.SetBraveAPIKey("brave-123")
	if svc.braveAPIKey != "brave-123" {
		t.Errorf("expected braveAPIKey=brave-123, got %s", svc.braveAPIKey)
	}
}

func TestService_SetDisabledTools(t *testing.T) {
	svc := &Service{disabledTools: map[string]bool{}}

	svc.SetDisabledTools(map[string]bool{"bash": true, "file_write": true, "nope": false})

	if !svc.disabledTools["bash"] {
		t.Error("expected bash disabled")
	}
	if !svc.disabledTools["file_write"] {
		t.Error("expected file_write disabled")
	}
	if svc.disabledTools["nope"] {
		t.Error("expected nope=false to be excluded")
	}
}

func TestService_SetGitAvailable(t *testing.T) {
	svc := &Service{}
	svc.SetGitAvailable(true, "/repo")
	if !svc.gitAvailable {
		t.Error("expected gitAvailable=true")
	}
	if svc.gitRepoRoot != "/repo" {
		t.Errorf("expected gitRepoRoot=/repo, got %s", svc.gitRepoRoot)
	}
}

func TestService_SetUtilityModels(t *testing.T) {
	t.Run("SetModelCompact stores value", func(t *testing.T) {
		svc := &Service{}
		svc.SetModelCompact("claude-haiku-4-5-20251001")
		if svc.modelCompact != "claude-haiku-4-5-20251001" {
			t.Errorf("expected claude-haiku-4-5-20251001, got %s", svc.modelCompact)
		}
	})

	t.Run("SetModelTitle stores value", func(t *testing.T) {
		svc := &Service{}
		svc.SetModelTitle("gpt-4o-mini")
		if svc.modelTitle != "gpt-4o-mini" {
			t.Errorf("expected gpt-4o-mini, got %s", svc.modelTitle)
		}
	})

	t.Run("SetModelTags stores value", func(t *testing.T) {
		svc := &Service{}
		svc.SetModelTags("claude-haiku-4-5-20251001")
		if svc.modelTags != "claude-haiku-4-5-20251001" {
			t.Errorf("expected claude-haiku-4-5-20251001, got %s", svc.modelTags)
		}
	})
}

func TestService_SetAllowedTools(t *testing.T) {
	svc := &Service{}

	// nil = all tools
	svc.SetAllowedTools(nil)
	if svc.allowedTools != nil {
		t.Error("expected nil allowedTools after setting nil")
	}

	// Set specific tools
	svc.SetAllowedTools([]string{"file_read", "bash", "grep"})
	if svc.allowedTools == nil {
		t.Fatal("expected non-nil allowedTools")
	}
	if len(svc.allowedTools) != 3 {
		t.Errorf("expected 3 allowed tools, got %d", len(svc.allowedTools))
	}
	if !svc.allowedTools["file_read"] {
		t.Error("expected file_read allowed")
	}
	if svc.allowedTools["file_write"] {
		t.Error("expected file_write not allowed")
	}
}

func TestService_SetMaxTokensPerTurn(t *testing.T) {
	svc := &Service{}
	if svc.maxTokensPerTurn != 0 {
		t.Error("expected default 0")
	}
	svc.SetMaxTokensPerTurn(50000)
	if svc.maxTokensPerTurn != 50000 {
		t.Errorf("expected 50000, got %d", svc.maxTokensPerTurn)
	}
}

func TestService_SetMaxIterations(t *testing.T) {
	svc := &Service{}
	if svc.maxIterations != 0 {
		t.Error("expected default 0")
	}
	svc.SetMaxIterations(10)
	if svc.maxIterations != 10 {
		t.Errorf("expected 10, got %d", svc.maxIterations)
	}
}
