// Copyright (c) 2026 muxd.sh by Bata Labs
// SPDX-License-Identifier: MIT

package agent

import (
	"testing"

	"github.com/batalabs/muxd/internal/domain"
	"github.com/batalabs/muxd/internal/provider"
)

func TestService_SpawnSubAgent(t *testing.T) {
	server := fakeSSEServer(t, []domain.ContentBlock{
		{Type: "text", Text: "sub-agent response"},
	}, "end_turn", 10, 5)
	defer server.Close()

	origURL := provider.TestAPIURL
	provider.TestAPIURL = server.URL
	defer func() { provider.TestAPIURL = origURL }()

	svc := &Service{
		apiKey:        "fake",
		modelID:       "fake",
		prov:          &testAnthropicProvider{},
		Cwd:           "/tmp",
		disabledTools: map[string]bool{},
	}

	result, err := svc.SpawnSubAgent("test task", "do something")
	if err != nil {
		t.Fatalf("SpawnSubAgent: %v", err)
	}
	if result != "sub-agent response" {
		t.Errorf("expected 'sub-agent response', got %q", result)
	}
}

func TestService_SpawnSubAgent_propagatesDisabledTools(t *testing.T) {
	// The sub-agent should inherit disabled tools from the parent.
	// We'll make the fake server return a tool_use for a disabled tool,
	// but since the tool specs won't include it, the model won't call it.
	// Instead we just verify the sub runs and completes.
	server := fakeSSEServer(t, []domain.ContentBlock{
		{Type: "text", Text: "ok"},
	}, "end_turn", 10, 5)
	defer server.Close()

	origURL := provider.TestAPIURL
	provider.TestAPIURL = server.URL
	defer func() { provider.TestAPIURL = origURL }()

	svc := &Service{
		apiKey:        "fake",
		modelID:       "fake",
		prov:          &testAnthropicProvider{},
		Cwd:           "/tmp",
		disabledTools: map[string]bool{"bash": true},
	}

	result, err := svc.SpawnSubAgent("test", "prompt")
	if err != nil {
		t.Fatalf("SpawnSubAgent: %v", err)
	}
	if result != "ok" {
		t.Errorf("expected 'ok', got %q", result)
	}
}

func TestCloneForSubAgent_InheritsFullDelegationSurface(t *testing.T) {
	parent := &Service{
		apiKey:         "key",
		modelID:        "model",
		Cwd:            "/work",
		disabledTools:  map[string]bool{"web_search": true},
		thinkingBudget: 8192,
		braveAPIKey:    "brave-key",
		textbeltAPIKey: "textbelt-key",
		chatMode:       "architect",
		gitAvailable:   true,
		gitRepoRoot:    "/work/.git",
	}
	sub := parent.cloneForSubAgent()
	if !sub.isSubAgent {
		t.Errorf("sub.isSubAgent = false; want true")
	}
	if sub.apiKey != "key" {
		t.Errorf("apiKey not inherited: %q", sub.apiKey)
	}
	if sub.modelID != "model" {
		t.Errorf("modelID not inherited: %q", sub.modelID)
	}
	if sub.Cwd != "/work" {
		t.Errorf("Cwd not inherited: %q", sub.Cwd)
	}
	if !sub.disabledTools["web_search"] {
		t.Errorf("disabledTools not inherited")
	}
	if sub.thinkingBudget != 8192 {
		t.Errorf("thinkingBudget not inherited: %d", sub.thinkingBudget)
	}
	if sub.braveAPIKey != "brave-key" {
		t.Errorf("braveAPIKey not inherited: %q", sub.braveAPIKey)
	}
	if sub.textbeltAPIKey != "textbelt-key" {
		t.Errorf("textbeltAPIKey not inherited: %q", sub.textbeltAPIKey)
	}
	if sub.chatMode != "architect" {
		t.Errorf("chatMode not inherited: %q", sub.chatMode)
	}
	if !sub.gitAvailable {
		t.Errorf("gitAvailable not inherited")
	}
	if sub.gitRepoRoot != "/work/.git" {
		t.Errorf("gitRepoRoot not inherited: %q", sub.gitRepoRoot)
	}
	// Verify disabledTools is a copy, not shared.
	sub.disabledTools["bash"] = true
	if parent.disabledTools["bash"] {
		t.Errorf("disabledTools mutation leaked to parent")
	}
}
