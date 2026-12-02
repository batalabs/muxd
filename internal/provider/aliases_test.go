// Copyright (c) 2026 muxd.sh by Bata Labs
// SPDX-License-Identifier: MIT

package provider

import (
	"strings"
	"testing"

	"github.com/batalabs/muxd/internal/domain"
)

func TestResolveModel(t *testing.T) {
	tests := []struct {
		input  string
		expect string
	}{
		{"", DefaultAnthropicModel},
		{"  ", DefaultAnthropicModel},
		{"claude-sonnet", "claude-sonnet-4-6"},
		{"claude-haiku", "claude-haiku-4-5-20251001"},
		{"claude-opus", "claude-opus-4-6"},
		{"Claude-Sonnet", "claude-sonnet-4-6"},
		{"anthropic/claude-sonnet-4-6", "claude-sonnet-4-6"},
		{"anthropic.claude-sonnet-4-6", "claude-sonnet-4-6"},
		{"custom-model-id", "custom-model-id"},
	}
	for _, tt := range tests {
		t.Run(tt.input, func(t *testing.T) {
			if got := ResolveModel(tt.input); got != tt.expect {
				t.Errorf("ResolveModel(%q) = %q, want %q", tt.input, got, tt.expect)
			}
		})
	}
}

func TestModelCost(t *testing.T) {
	orig := PricingMap
	defer func() { PricingMap = orig }()

	PricingMap = map[string]domain.ModelPricing{
		"test-model": {InputPerMillion: 3.0, OutputPerMillion: 15.0},
	}

	tests := []struct {
		name   string
		model  string
		input  int
		output int
		expect float64
	}{
		{"known model", "test-model", 1_000_000, 1_000_000, 18.0},
		{"unknown model", "unknown", 1_000_000, 1_000_000, 0},
		{"zero tokens", "test-model", 0, 0, 0},
		{"only input", "test-model", 1_000_000, 0, 3.0},
		{"only output", "test-model", 0, 1_000_000, 15.0},
		{"fractional", "test-model", 500_000, 100_000, 3.0*0.5 + 15.0*0.1},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := ModelCost(tt.model, tt.input, tt.output)
			if got != tt.expect {
				t.Errorf("ModelCost() = %f, want %f", got, tt.expect)
			}
		})
	}
}

func TestModelCostWithCache(t *testing.T) {
	orig := PricingMap
	defer func() { PricingMap = orig }()

	PricingMap = map[string]domain.ModelPricing{
		"test-model": {InputPerMillion: 10.0, OutputPerMillion: 30.0},
	}

	t.Run("cache discount applied", func(t *testing.T) {
		// 1M input, 500K cache read -> effective = 1M - 500K + 50K = 550K
		cost := ModelCostWithCache("test-model", 1_000_000, 0, 0, 500_000)
		expected := (550_000.0 / 1_000_000) * 10.0
		if cost != expected {
			t.Errorf("cost = %f, want %f", cost, expected)
		}
	})

	t.Run("negative effective clamped to zero", func(t *testing.T) {
		// 100K input, 1M cache read -> would be negative, clamped to 0
		cost := ModelCostWithCache("test-model", 100_000, 0, 0, 1_000_000)
		if cost != 0 {
			t.Errorf("cost = %f, want 0 (clamped)", cost)
		}
	})
}

func TestSetPricingMap(t *testing.T) {
	orig := PricingMap
	defer func() { PricingMap = orig }()

	m := map[string]domain.ModelPricing{"x": {InputPerMillion: 1.0}}
	SetPricingMap(m)
	if PricingMap["x"].InputPerMillion != 1.0 {
		t.Error("SetPricingMap did not set map")
	}
}

// allBuiltinTools is the full list of 41 built-in tool names, used by
// TestBuildSystemPrompt subtests that exercise non-tool-list behavior.
var allBuiltinTools = []string{
	"file_read", "file_write", "file_edit",
	"bash", "bash_background", "bash_output", "bash_kill", "bash_list",
	"grep", "glob", "list_files",
	"ask_user",
	"todo_read", "todo_write",
	"web_search", "web_fetch", "http_request",
	"patch_apply",
	"plan_enter", "plan_exit",
	"task",
	"parallel",
	"git_status",
	"memory_read", "memory_write",
	"schedule_task", "schedule_list", "schedule_cancel",
	"sms_send", "sms_status", "sms_schedule",
	"hub_discovery", "hub_dispatch",
	"tool_create", "tool_register", "tool_list_custom",
	"log_read",
	"consult",
	"think",
	"lsp", "go_lsp",
}

func TestBuildSystemPrompt(t *testing.T) {
	t.Run("without MCP tools", func(t *testing.T) {
		prompt := BuildSystemPrompt("/tmp/project", nil, "", "", "", allBuiltinTools)
		if !strings.Contains(prompt, "/tmp/project") {
			t.Error("expected cwd in prompt")
		}
		if !strings.Contains(prompt, "Tools available (41)") {
			t.Error("expected 41 tools in prompt")
		}
		if strings.Contains(prompt, "MCP Servers:") {
			t.Error("should not contain MCP section without tools")
		}
		if strings.Contains(prompt, "Project Memory:") {
			t.Error("should not contain Project Memory section without memory")
		}
		if strings.Contains(prompt, "Current Mode:") {
			t.Error("should not contain mode section in code mode")
		}
		if strings.Contains(prompt, "Codebase Structure:") {
			t.Error("should not contain Codebase Structure section without repo map")
		}
	})

	t.Run("with MCP tools", func(t *testing.T) {
		prompt := BuildSystemPrompt("/tmp", []string{"mcp__fs__read", "mcp__fs__write"}, "", "", "", allBuiltinTools)
		if !strings.Contains(prompt, "Tools available (43)") {
			t.Error("expected 43 tools (41 + 2 MCP)")
		}
		if !strings.Contains(prompt, "MCP Servers:") {
			t.Error("expected MCP section")
		}
		if !strings.Contains(prompt, "mcp__fs__read") {
			t.Error("expected MCP tool names in prompt")
		}
	})

	t.Run("with memory", func(t *testing.T) {
		prompt := BuildSystemPrompt("/tmp", nil, "auth: JWT tokens\ndb: SQLite", "", "", allBuiltinTools)
		if !strings.Contains(prompt, "Project Memory:") {
			t.Error("expected Project Memory section")
		}
		if !strings.Contains(prompt, "auth: JWT tokens") {
			t.Error("expected memory facts in prompt")
		}
	})

	t.Run("without memory", func(t *testing.T) {
		prompt := BuildSystemPrompt("/tmp", nil, "", "", "", allBuiltinTools)
		if strings.Contains(prompt, "Project Memory:") {
			t.Error("should not contain Project Memory section with empty memory")
		}
	})

	t.Run("memory tools listed", func(t *testing.T) {
		prompt := BuildSystemPrompt("/tmp", nil, "", "", "", allBuiltinTools)
		if !strings.Contains(prompt, "memory_read, memory_write") {
			t.Error("expected memory tools in prompt")
		}
	})

	t.Run("ask mode guidance", func(t *testing.T) {
		prompt := BuildSystemPrompt("/tmp", nil, "", "ask", "", allBuiltinTools)
		if !strings.Contains(prompt, "Current Mode: ASK") {
			t.Error("expected ASK mode section")
		}
		if !strings.Contains(prompt, "read-only") {
			t.Error("expected read-only guidance")
		}
	})

	t.Run("architect mode guidance", func(t *testing.T) {
		prompt := BuildSystemPrompt("/tmp", nil, "", "architect", "", allBuiltinTools)
		if !strings.Contains(prompt, "Current Mode: ARCHITECT") {
			t.Error("expected ARCHITECT mode section")
		}
		if !strings.Contains(prompt, "step-by-step implementation plan") {
			t.Error("expected planning guidance")
		}
	})

	t.Run("with repo map", func(t *testing.T) {
		repoMap := "main.go\n├── func main()\n└── func run()\n"
		prompt := BuildSystemPrompt("/tmp", nil, "", "", repoMap, allBuiltinTools)
		if !strings.Contains(prompt, "Codebase Structure:") {
			t.Error("expected Codebase Structure section")
		}
		if !strings.Contains(prompt, "func main()") {
			t.Error("expected repo map content in prompt")
		}
	})

	t.Run("without repo map", func(t *testing.T) {
		prompt := BuildSystemPrompt("/tmp", nil, "", "", "", allBuiltinTools)
		if strings.Contains(prompt, "Codebase Structure:") {
			t.Error("should not contain Codebase Structure section without repo map")
		}
	})
}

func TestBuildSystemPrompt_OmitsDisabledTools(t *testing.T) {
	// Caller passes only read-only tools (plan-mode-style). The "Tools
	// available" section must NOT list bash, file_write, file_edit, or
	// patch_apply. (These names may still appear in the static guidelines
	// prose, so we test only the tools-listing block.)
	allowed := []string{"file_read", "grep", "list_files", "todo_read"}
	prompt := BuildSystemPrompt("/cwd", nil, "", "code", "", allowed)

	// Extract the "Tools available" section up to the first blank line after it.
	const header = "Tools available"
	start := strings.Index(prompt, header)
	if start == -1 {
		t.Fatalf("tools section not found in prompt")
	}
	// Find the next blank line after the header to bound the tools block.
	toolsSection := prompt[start:]
	if end := strings.Index(toolsSection, "\n\n"); end != -1 {
		toolsSection = toolsSection[:end]
	}

	for _, denied := range []string{"file_write", "file_edit", "bash", "patch_apply"} {
		if strings.Contains(toolsSection, denied) {
			t.Errorf("tools section should not mention disabled tool %q:\n%s", denied, toolsSection)
		}
	}
	for _, ok := range allowed {
		if !strings.Contains(toolsSection, ok) {
			t.Errorf("tools section should mention allowed tool %q:\n%s", ok, toolsSection)
		}
	}
}

func TestBuildSystemPrompt_ToolCountMatchesList(t *testing.T) {
	allowed := []string{"file_read", "grep", "bash"}
	prompt := BuildSystemPrompt("/cwd", nil, "", "code", "", allowed)
	// The count should be 3 (allowed) + 0 (mcp) = 3.
	if !strings.Contains(prompt, "(3)") {
		t.Errorf("expected '(3)' tool count, prompt was:\n%s", prompt)
	}
}

func TestCheapModel(t *testing.T) {
	tests := []struct {
		provider string
		want     string
	}{
		{"anthropic", "claude-haiku-4-5-20251001"},
		{"openai", "gpt-4o-mini"},
		{"mistral", "mistral-small-latest"},
		{"grok", "grok-3-mini"},
		{"ollama", ""},
		{"unknown", ""},
		{"", ""},
	}
	for _, tt := range tests {
		t.Run(tt.provider, func(t *testing.T) {
			got := CheapModel(tt.provider)
			if got != tt.want {
				t.Errorf("CheapModel(%q) = %q, want %q", tt.provider, got, tt.want)
			}
		})
	}
}
