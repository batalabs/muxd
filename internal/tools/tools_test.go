// Copyright (c) 2026 muxd.sh by Bata Labs
// SPDX-License-Identifier: MIT

package tools

import (
	"slices"
	"testing"
)

func TestFindTool(t *testing.T) {
	t.Run("finds known tool", func(t *testing.T) {
		tool, ok := FindTool("file_read")
		if !ok {
			t.Fatal("expected to find file_read tool")
		}
		if tool.Spec.Name != "file_read" {
			t.Errorf("expected name file_read, got %s", tool.Spec.Name)
		}
	})

	t.Run("returns false for unknown tool", func(t *testing.T) {
		_, ok := FindTool("nonexistent_tool")
		if ok {
			t.Fatal("expected to not find nonexistent tool")
		}
	})
}

func TestAllToolSpecs(t *testing.T) {
	specs := AllToolSpecs()

	t.Run("correct count", func(t *testing.T) {
		expected := 41 // + lsp, go_lsp, bash_background/output/kill/list
		if len(specs) != expected {
			t.Errorf("expected %d tools, got %d", expected, len(specs))
		}
	})

	t.Run("all have names", func(t *testing.T) {
		for _, s := range specs {
			if s.Name == "" {
				t.Error("tool has empty name")
			}
		}
	})
}

func TestToolNames(t *testing.T) {
	names := ToolNames()
	if len(names) == 0 {
		t.Fatal("expected at least one tool name")
	}
	// Should be sorted.
	for i := 1; i < len(names); i++ {
		if names[i] < names[i-1] {
			t.Errorf("names not sorted: %q comes after %q", names[i], names[i-1])
		}
	}
	// Spot-check a few known tools.
	nameSet := make(map[string]bool)
	for _, n := range names {
		nameSet[n] = true
	}
	for _, want := range []string{"file_read", "bash", "grep", "sms_send"} {
		if !nameSet[want] {
			t.Errorf("expected %q in tool names", want)
		}
	}
}

func TestToolDisplayName(t *testing.T) {
	tests := []struct {
		name string
		want string
	}{
		{"web_search", "web_search_brave"},
		{"file_read", "file_read"},
		{"bash", "bash"},
		{"", ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := ToolDisplayName(tt.name)
			if got != tt.want {
				t.Errorf("ToolDisplayName(%q) = %q, want %q", tt.name, got, tt.want)
			}
		})
	}
}

func TestNormalizeToolName(t *testing.T) {
	tests := []struct {
		input string
		want  string
	}{
		{"web_search_brave", "web_search"},
		{"WEB_SEARCH_BRAVE", "web_search"},
		{"  Web_Search_Brave  ", "web_search"},
		{"file_read", "file_read"},
		{"BASH", "bash"},
		{"  Grep  ", "grep"},
		{"", ""},
	}
	for _, tt := range tests {
		t.Run(tt.input, func(t *testing.T) {
			got := NormalizeToolName(tt.input)
			if got != tt.want {
				t.Errorf("NormalizeToolName(%q) = %q, want %q", tt.input, got, tt.want)
			}
		})
	}
}

func TestToolRiskTags(t *testing.T) {
	tests := []struct {
		name string
		want []string
	}{
		{"bash", []string{"shell", "write"}},
		{"file_write", []string{"write"}},
		{"file_edit", []string{"write"}},
		{"patch_apply", []string{"write"}},
		{"web_fetch", []string{"network"}},
		{"web_search", []string{"network"}},
		{"http_request", []string{"network", "write"}},
		{"mcp__server__tool", []string{"mcp"}},
		{"file_read", nil},
		{"grep", nil},
		{"list_files", nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := ToolRiskTags(tt.name)
			if len(got) != len(tt.want) {
				t.Fatalf("ToolRiskTags(%q) = %v, want %v", tt.name, got, tt.want)
			}
			for i := range got {
				if got[i] != tt.want[i] {
					t.Errorf("ToolRiskTags(%q)[%d] = %q, want %q", tt.name, i, got[i], tt.want[i])
				}
			}
		})
	}
}

func TestToolProfileDisabledSet(t *testing.T) {
	t.Run("safe profile disables dangerous tools", func(t *testing.T) {
		disabled := ToolProfileDisabledSet("safe")
		for _, name := range []string{"bash", "web_fetch", "web_search", "http_request"} {
			if !disabled[name] {
				t.Errorf("expected %q disabled in safe profile", name)
			}
		}
		if disabled["file_read"] {
			t.Error("file_read should not be disabled in safe profile")
		}
	})

	t.Run("coder profile disables nothing", func(t *testing.T) {
		disabled := ToolProfileDisabledSet("coder")
		if len(disabled) != 0 {
			t.Errorf("expected empty map for coder, got %v", disabled)
		}
	})

	t.Run("research profile disables write tools", func(t *testing.T) {
		disabled := ToolProfileDisabledSet("research")
		for _, name := range []string{"file_write", "file_edit", "patch_apply", "bash"} {
			if !disabled[name] {
				t.Errorf("expected %q disabled in research profile", name)
			}
		}
		if disabled["grep"] {
			t.Error("grep should not be disabled in research profile")
		}
	})

	t.Run("safe and research profiles disable every shell tool", func(t *testing.T) {
		for _, profile := range []string{"safe", "research"} {
			disabled := ToolProfileDisabledSet(profile)
			for _, name := range []string{"bash", "bash_background", "tool_create", "tool_register"} {
				if !disabled[name] {
					t.Errorf("profile %q leaves shell tool %q enabled", profile, name)
				}
				if !slices.Contains(ToolRiskTags(name), "shell") {
					t.Errorf("ToolRiskTags(%q) = %v, want a shell tag", name, ToolRiskTags(name))
				}
			}
		}
	})

	t.Run("unknown profile returns empty map", func(t *testing.T) {
		disabled := ToolProfileDisabledSet("nonexistent")
		if len(disabled) != 0 {
			t.Errorf("expected empty map for unknown profile, got %v", disabled)
		}
	})

	t.Run("case insensitive", func(t *testing.T) {
		disabled := ToolProfileDisabledSet("  SAFE  ")
		if !disabled["bash"] {
			t.Error("expected bash disabled for uppercase SAFE")
		}
	})
}

func TestAllTools_CachedIdentity(t *testing.T) {
	a := AllTools()
	b := AllTools()
	// Cached slice should be the same backing array — the same first ToolDef pointer.
	if len(a) == 0 || len(b) == 0 {
		t.Fatalf("AllTools returned empty slice")
	}
	if &a[0] != &b[0] {
		t.Fatalf("AllTools must return cached slice; got different backing array on second call")
	}
}

func TestFindTool_O1Lookup(t *testing.T) {
	// Sanity check that FindTool works for a known tool.
	td, ok := FindTool("bash")
	if !ok {
		t.Fatalf("FindTool(bash) returned ok=false")
	}
	if td.Spec.Name != "bash" {
		t.Fatalf("FindTool(bash) returned wrong tool: %q", td.Spec.Name)
	}
	// Unknown tool returns false.
	if _, ok := FindTool("nonexistent_tool_xyz"); ok {
		t.Fatalf("FindTool(nonexistent) should return ok=false")
	}
}
