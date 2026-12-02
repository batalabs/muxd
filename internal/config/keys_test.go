// Copyright (c) 2026 muxd.sh by Bata Labs
// SPDX-License-Identifier: MIT

package config

import (
	"testing"
)

func TestParseBoolish(t *testing.T) {
	tests := []struct {
		input   string
		want    bool
		wantErr bool
	}{
		{"true", true, false},
		{"True", true, false},
		{"TRUE", true, false},
		{"on", true, false},
		{"yes", true, false},
		{"1", true, false},
		{"false", false, false},
		{"False", false, false},
		{"off", false, false},
		{"no", false, false},
		{"0", false, false},
		{"maybe", false, true},
		{"", false, true},
	}
	for _, tt := range tests {
		t.Run(tt.input, func(t *testing.T) {
			got, err := ParseBoolish(tt.input)
			if tt.wantErr {
				if err == nil {
					t.Error("expected error")
				}
				return
			}
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if got != tt.want {
				t.Errorf("ParseBoolish(%q) = %v, want %v", tt.input, got, tt.want)
			}
		})
	}
}

func TestDisabledToolsSet(t *testing.T) {
	tests := []struct {
		name  string
		input string
		want  map[string]bool
	}{
		{"empty", "", map[string]bool{}},
		{"single tool", "sms_send", map[string]bool{"sms_send": true}},
		{"multiple tools", "sms_send,web_fetch,bash", map[string]bool{"sms_send": true, "web_fetch": true, "bash": true}},
		{"with spaces", " sms_send , web_fetch ", map[string]bool{"sms_send": true, "web_fetch": true}},
		{"trailing comma", "sms_send,", map[string]bool{"sms_send": true}},
		{"uppercase normalized", "SMS_SEND,WEB_FETCH", map[string]bool{"sms_send": true, "web_fetch": true}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			p := Preferences{ToolsDisabled: tt.input}
			got := p.DisabledToolsSet()
			if len(got) != len(tt.want) {
				t.Fatalf("expected %d entries, got %d", len(tt.want), len(got))
			}
			for k, v := range tt.want {
				if got[k] != v {
					t.Errorf("expected %q=%v, got %v", k, v, got[k])
				}
			}
		})
	}
}

func TestScheduledAllowedToolsSet(t *testing.T) {
	t.Run("empty uses defaults", func(t *testing.T) {
		p := Preferences{}
		got := p.ScheduledAllowedToolsSet()
		defaults := []string{"file_read", "grep", "list_files", "git_status", "web_search", "web_fetch", "todo_read"}
		for _, name := range defaults {
			if !got[name] {
				t.Errorf("expected default tool %q to be allowed", name)
			}
		}
		if len(got) != len(defaults) {
			t.Errorf("expected %d default tools, got %d", len(defaults), len(got))
		}
	})

	t.Run("custom tools", func(t *testing.T) {
		p := Preferences{SchedulerAllowedTools: "bash,file_write"}
		got := p.ScheduledAllowedToolsSet()
		if !got["bash"] || !got["file_write"] {
			t.Error("expected custom tools to be allowed")
		}
		if got["sms_send"] {
			t.Error("expected default tools to NOT be included when custom set")
		}
	})

	t.Run("with spaces and trailing comma", func(t *testing.T) {
		p := Preferences{SchedulerAllowedTools: " bash , file_write ,"}
		got := p.ScheduledAllowedToolsSet()
		if len(got) != 2 {
			t.Errorf("expected 2 tools, got %d", len(got))
		}
	})
}

func TestGet_additionalKeys(t *testing.T) {
	p := DefaultPreferences()
	p.ToolsDisabled = "web_fetch,bash"

	tests := []struct {
		key  string
		want string
	}{
		{"tools.disabled", "web_fetch,bash"},
		{"nonexistent", ""},
	}
	for _, tt := range tests {
		t.Run(tt.key, func(t *testing.T) {
			got := p.Get(tt.key)
			if got != tt.want {
				t.Errorf("Get(%q) = %q, want %q", tt.key, got, tt.want)
			}
		})
	}
}

func TestSet_additionalKeys(t *testing.T) {
	p := DefaultPreferences()

	keys := []struct {
		key   string
		value string
	}{
		{"tools.disabled", "web_fetch"},
		{"scheduler.allowed_tools", "bash,file_read"},
	}

	for _, tt := range keys {
		if err := p.Set(tt.key, tt.value); err != nil {
			t.Errorf("Set(%q, %q) error: %v", tt.key, tt.value, err)
		}
	}

	if p.ToolsDisabled != "web_fetch" {
		t.Errorf("ToolsDisabled = %q", p.ToolsDisabled)
	}
}

func TestSet_boolishKeys(t *testing.T) {
	tests := []struct {
		key   string
		value string
		want  bool
	}{
		{"footer.tokens", "off", false},
		{"footer.cost", "no", false},
		{"footer.cwd", "0", false},
		{"footer.session", "yes", true},
		{"footer.keybindings", "on", true},
	}
	for _, tt := range tests {
		t.Run(tt.key+"="+tt.value, func(t *testing.T) {
			p := DefaultPreferences()
			if err := p.Set(tt.key, tt.value); err != nil {
				t.Fatalf("Set error: %v", err)
			}
			got := p.Get(tt.key)
			wantStr := "false"
			if tt.want {
				wantStr = "true"
			}
			if got != wantStr {
				t.Errorf("Get(%q) = %q, want %q", tt.key, got, wantStr)
			}
		})
	}
}

func TestSet_invalidBoolValue(t *testing.T) {
	p := DefaultPreferences()
	err := p.Set("footer.tokens", "maybe")
	if err == nil {
		t.Fatal("expected error for invalid bool value")
	}
}

func TestPerTaskModelConfig(t *testing.T) {
	t.Run("Set and Get model.compact", func(t *testing.T) {
		p := DefaultPreferences()
		if err := p.Set("model.compact", "claude-haiku"); err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if got := p.Get("model.compact"); got != "claude-haiku" {
			t.Errorf("expected claude-haiku, got %s", got)
		}
	})

	t.Run("Set and Get model.title", func(t *testing.T) {
		p := DefaultPreferences()
		if err := p.Set("model.title", "gpt-4o-mini"); err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if got := p.Get("model.title"); got != "gpt-4o-mini" {
			t.Errorf("expected gpt-4o-mini, got %s", got)
		}
	})

	t.Run("Set and Get model.tags", func(t *testing.T) {
		p := DefaultPreferences()
		if err := p.Set("model.tags", "claude-haiku"); err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if got := p.Get("model.tags"); got != "claude-haiku" {
			t.Errorf("expected claude-haiku, got %s", got)
		}
	})

	t.Run("appears in All()", func(t *testing.T) {
		p := DefaultPreferences()
		_ = p.Set("model.compact", "claude-haiku")
		found := false
		for _, e := range p.All() {
			if e.Key == "model.compact" && e.Value == "claude-haiku" {
				found = true
			}
		}
		if !found {
			t.Error("model.compact not found in All()")
		}
	})

	t.Run("appears in models config group", func(t *testing.T) {
		p := DefaultPreferences()
		_ = p.Set("model.compact", "claude-haiku")
		group := p.GroupByName("models")
		if group == nil {
			t.Fatal("models group not found")
		}
		found := false
		for _, e := range group.Entries {
			if e.Key == "model.compact" {
				found = true
			}
		}
		if !found {
			t.Error("model.compact not in models group")
		}
	})
}
