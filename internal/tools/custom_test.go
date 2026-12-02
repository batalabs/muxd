// Copyright (c) 2026 muxd.sh by Bata Labs
// SPDX-License-Identifier: MIT

package tools

import (
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"

	"github.com/batalabs/muxd/internal/provider"
)

func TestPosixEscape(t *testing.T) {
	tests := []struct {
		in, want string
	}{
		{"plain", "plain"},
		{"a b", "'a b'"},
		{"a&b", "'a&b'"},
		{"it's", `'it'\''s'`},
	}
	for _, tt := range tests {
		if got := posixEscape(tt.in); got != tt.want {
			t.Errorf("posixEscape(%q) = %q, want %q", tt.in, got, tt.want)
		}
	}
}

// TestCmdEscape locks in that values interpolated into a cmd.exe command are
// quoted so shell operators cannot break out, and that expansion
// metacharacters are neutralized.
func TestCmdEscape(t *testing.T) {
	tests := []struct {
		in, want string
	}{
		{"plain", "plain"},
		{"a & echo INJECTED", `"a & echo INJECTED"`},
		{"a | b", `"a | b"`},
		{"a > b", `"a > b"`},
		{`he said "hi"`, `"he said ""hi"""`},
		{"50%PATH%off", "50PATHoff"}, // % stripped to prevent %VAR% expansion; no operators left
		{"a!b c", `"ab c"`},          // ! stripped (delayed expansion); space forces quoting
	}
	for _, tt := range tests {
		if got := cmdEscape(tt.in); got != tt.want {
			t.Errorf("cmdEscape(%q) = %q, want %q", tt.in, got, tt.want)
		}
	}
}

// TestCustomTool_noCommandInjection runs a real shell with an injection payload
// and asserts the whole value arrives as one literal argument. On Windows the
// payload relies on cmd.exe ignoring single quotes.
func TestCustomTool_noCommandInjection(t *testing.T) {
	r := NewCustomToolRegistry()
	if err := r.Register(&CustomToolDef{Name: "echoer", Command: "echo {{q}}"}); err != nil {
		t.Fatalf("register: %v", err)
	}

	// If the "&" were interpreted as a command separator, the injected
	// "echo B" would run as a second command and emit "B" on its own line.
	// A neutralized payload is echoed as a single literal line.
	out, err := r.Execute("echoer", map[string]any{"q": "a & echo INJECTED"}, "")
	if err != nil {
		t.Fatalf("execute: %v", err)
	}
	out = strings.TrimSpace(out)

	if strings.Contains(out, "\n") {
		t.Errorf("injection succeeded — payload split into multiple commands: %q", out)
	}
	if !strings.Contains(out, "a & echo INJECTED") {
		t.Errorf("expected the full payload echoed as one literal argument, got: %q", out)
	}
}

func TestCustomTool_noCommandInjectionThroughQuotes(t *testing.T) {
	r := NewCustomToolRegistry()
	if err := r.Register(&CustomToolDef{Name: "echoer", Command: "echo {{q}}"}); err != nil {
		t.Fatalf("register: %v", err)
	}
	payloads := []string{
		`a" & echo INJECTED & "`,
		`a"" & echo INJECTED & ""`,
		`a\" & echo INJECTED & \"`,
		`a' ; echo INJECTED ; '`,
	}
	for _, p := range payloads {
		t.Run(p, func(t *testing.T) {
			out, err := r.Execute("echoer", map[string]any{"q": p}, t.TempDir())
			if err != nil {
				t.Fatalf("execute: %v", err)
			}
			out = strings.TrimSpace(out)
			if strings.Contains(out, "\n") || strings.Count(out, "INJECTED") != 1 {
				t.Errorf("payload escaped its quoting: %q", out)
			}
			for _, line := range strings.Split(out, "\n") {
				if strings.TrimSpace(line) == "INJECTED" {
					t.Errorf("injected command ran: %q", out)
				}
			}
		})
	}
}

func TestCustomToolRegistry_RegisterAndFind(t *testing.T) {
	reg := NewCustomToolRegistry()
	def := &CustomToolDef{
		Name:        "my_tool",
		Description: "does something",
		Command:     "echo hello",
	}
	if err := reg.Register(def); err != nil {
		t.Fatalf("Register returned unexpected error: %v", err)
	}
	got := reg.Find("my_tool")
	if got == nil {
		t.Fatal("Find returned nil for registered tool")
	}
	if got.Name != "my_tool" {
		t.Errorf("Find returned wrong tool: got %q, want %q", got.Name, "my_tool")
	}
}

func TestCustomToolRegistry_FindUnknown(t *testing.T) {
	reg := NewCustomToolRegistry()
	got := reg.Find("nonexistent")
	if got != nil {
		t.Errorf("Find returned non-nil for unknown tool: %v", got)
	}
}

func TestCustomToolRegistry_All(t *testing.T) {
	reg := NewCustomToolRegistry()
	defs := []*CustomToolDef{
		{Name: "tool_a", Description: "first", Command: "echo a"},
		{Name: "tool_b", Description: "second", Script: "#!/bin/sh\necho b"},
	}
	for _, d := range defs {
		if err := reg.Register(d); err != nil {
			t.Fatalf("Register(%q) error: %v", d.Name, err)
		}
	}
	all := reg.All()
	if len(all) != 2 {
		t.Fatalf("All() returned %d tools, want 2", len(all))
	}
	names := make([]string, len(all))
	for i, d := range all {
		names[i] = d.Name
	}
	sort.Strings(names)
	if names[0] != "tool_a" || names[1] != "tool_b" {
		t.Errorf("All() returned unexpected names: %v", names)
	}
}

func TestCustomToolRegistry_RegisterValidation(t *testing.T) {
	cases := []struct {
		name    string
		def     *CustomToolDef
		wantErr bool
		errSub  string
	}{
		{
			name:    "empty name",
			def:     &CustomToolDef{Name: "", Command: "echo hi"},
			wantErr: true,
			errSub:  "name",
		},
		{
			name:    "invalid chars - starts with digit",
			def:     &CustomToolDef{Name: "1tool", Command: "echo hi"},
			wantErr: true,
			errSub:  "name",
		},
		{
			name:    "invalid chars - hyphen",
			def:     &CustomToolDef{Name: "my-tool", Command: "echo hi"},
			wantErr: true,
			errSub:  "name",
		},
		{
			name:    "too long name - 65 chars",
			def:     &CustomToolDef{Name: strings.Repeat("a", 65), Command: "echo hi"},
			wantErr: true,
			errSub:  "name",
		},
		{
			name:    "no command or script",
			def:     &CustomToolDef{Name: "valid_tool"},
			wantErr: true,
			errSub:  "command",
		},
		{
			name:    "builtin conflict - bash",
			def:     &CustomToolDef{Name: "bash", Command: "echo hi"},
			wantErr: true,
			errSub:  "built-in",
		},
		{
			name:    "valid command",
			def:     &CustomToolDef{Name: "my_cmd", Command: "echo hello"},
			wantErr: false,
		},
		{
			name:    "valid script",
			def:     &CustomToolDef{Name: "my_script", Script: "#!/bin/sh\necho hi"},
			wantErr: false,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			reg := NewCustomToolRegistry()
			err := reg.Register(tc.def)
			if tc.wantErr && err == nil {
				t.Errorf("expected error, got nil")
			}
			if !tc.wantErr && err != nil {
				t.Errorf("expected no error, got: %v", err)
			}
			if tc.wantErr && err != nil && tc.errSub != "" {
				if !strings.Contains(strings.ToLower(err.Error()), tc.errSub) {
					t.Errorf("error %q does not contain %q", err.Error(), tc.errSub)
				}
			}
		})
	}

	t.Run("duplicate name", func(t *testing.T) {
		reg := NewCustomToolRegistry()
		def := &CustomToolDef{Name: "dupe_tool", Command: "echo 1"}
		if err := reg.Register(def); err != nil {
			t.Fatalf("first Register failed: %v", err)
		}
		def2 := &CustomToolDef{Name: "dupe_tool", Command: "echo 2"}
		err := reg.Register(def2)
		if err == nil {
			t.Error("expected error for duplicate name, got nil")
		}
		if err != nil && !strings.Contains(strings.ToLower(err.Error()), "already") {
			t.Errorf("error %q does not mention duplicate", err.Error())
		}
	})
}

func TestSubstituteParams(t *testing.T) {
	cases := []struct {
		name   string
		tmpl   string
		params map[string]any
		want   string
	}{
		{
			name:   "simple substitution",
			tmpl:   "echo {{name}}",
			params: map[string]any{"name": "world"},
			want:   "echo world",
		},
		{
			name:   "multiple params",
			tmpl:   "greet {{first}} {{last}}",
			params: map[string]any{"first": "John", "last": "Doe"},
			want:   "greet John Doe",
		},
		{
			name:   "shell chars escaped",
			tmpl:   "echo {{msg}}",
			params: map[string]any{"msg": "hello world; rm -rf /"},
			want:   "echo " + shellEscape("hello world; rm -rf /"),
		},
		{
			name:   "no params passthrough",
			tmpl:   "echo hello",
			params: map[string]any{},
			want:   "echo hello",
		},
		{
			name:   "missing param placeholder stays",
			tmpl:   "echo {{missing}}",
			params: map[string]any{},
			want:   "echo {{missing}}",
		},
		{
			name:   "value with single quotes escaped",
			tmpl:   "echo {{msg}}",
			params: map[string]any{"msg": "it's a test"},
			want:   "echo " + shellEscape("it's a test"),
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := substituteParams(tc.tmpl, tc.params)
			if got != tc.want {
				t.Errorf("substituteParams(%q, %v) = %q, want %q", tc.tmpl, tc.params, got, tc.want)
			}
		})
	}
}

func TestCustomToolRegistry_Execute(t *testing.T) {
	reg := NewCustomToolRegistry()
	def := &CustomToolDef{
		Name:    "greet_cmd",
		Command: "echo hello {{name}}",
		Parameters: map[string]provider.ToolProp{
			"name": {Type: "string", Description: "name to greet"},
		},
	}
	if err := reg.Register(def); err != nil {
		t.Fatalf("Register error: %v", err)
	}

	out, err := reg.Execute("greet_cmd", map[string]any{"name": "world"}, "")
	if err != nil {
		t.Fatalf("Execute returned unexpected error: %v", err)
	}
	trimmed := strings.TrimSpace(out)
	if trimmed != "hello world" {
		t.Errorf("Execute output = %q, want %q", trimmed, "hello world")
	}
}

func TestCustomToolRegistry_ExecuteUnknown(t *testing.T) {
	reg := NewCustomToolRegistry()
	_, err := reg.Execute("no_such_tool", map[string]any{}, "")
	if err == nil {
		t.Error("expected error executing unknown tool, got nil")
	}
}

func TestCustomToolRegistry_Specs(t *testing.T) {
	reg := NewCustomToolRegistry()
	def := &CustomToolDef{
		Name:        "greet",
		Description: "greets someone",
		Parameters: map[string]provider.ToolProp{
			"name": {Type: "string", Description: "the name to greet"},
		},
		Required: []string{"name"},
		Command:  "echo hello",
	}
	if err := reg.Register(def); err != nil {
		t.Fatalf("Register error: %v", err)
	}

	specs := reg.Specs()
	if len(specs) != 1 {
		t.Fatalf("Specs() returned %d specs, want 1", len(specs))
	}

	spec := specs[0]
	if spec.Name != "greet" {
		t.Errorf("spec.Name = %q, want %q", spec.Name, "greet")
	}
	if spec.Description != "greets someone" {
		t.Errorf("spec.Description = %q, want %q", spec.Description, "greets someone")
	}
	if len(spec.Properties) != 1 {
		t.Errorf("spec.Properties len = %d, want 1", len(spec.Properties))
	}
	prop, ok := spec.Properties["name"]
	if !ok {
		t.Error("spec.Properties missing 'name' key")
	} else {
		if prop.Type != "string" {
			t.Errorf("prop.Type = %q, want %q", prop.Type, "string")
		}
		if prop.Description != "the name to greet" {
			t.Errorf("prop.Description = %q, want %q", prop.Description, "the name to greet")
		}
	}
	if len(spec.Required) != 1 || spec.Required[0] != "name" {
		t.Errorf("spec.Required = %v, want [name]", spec.Required)
	}
}

func TestCustomToolRegistry_SaveAndLoad(t *testing.T) {
	t.Helper()
	dir := t.TempDir()

	def := &CustomToolDef{
		Name:        "save_tool",
		Description: "a saved tool",
		Parameters: map[string]provider.ToolProp{
			"msg": {Type: "string", Description: "message"},
		},
		Required: []string{"msg"},
		Command:  "echo {{msg}}",
	}

	if err := SaveTool(dir, def); err != nil {
		t.Fatalf("SaveTool error: %v", err)
	}

	// Verify file was created.
	wantFile := filepath.Join(dir, "save_tool.json")
	if _, err := os.Stat(wantFile); err != nil {
		t.Fatalf("expected file %q to exist: %v", wantFile, err)
	}

	// Load into a fresh registry and verify round-trip.
	reg := NewCustomToolRegistry()
	if _, err := reg.LoadFromDir(dir); err != nil {
		t.Fatalf("LoadFromDir error: %v", err)
	}

	got := reg.Find("save_tool")
	if got == nil {
		t.Fatal("Find returned nil after LoadFromDir")
	}
	if got.Name != def.Name {
		t.Errorf("Name: got %q, want %q", got.Name, def.Name)
	}
	if got.Description != def.Description {
		t.Errorf("Description: got %q, want %q", got.Description, def.Description)
	}
	if got.Command != def.Command {
		t.Errorf("Command: got %q, want %q", got.Command, def.Command)
	}
	if !got.Persistent {
		t.Error("Persistent should be true after LoadFromDir")
	}
	if len(got.Required) != 1 || got.Required[0] != "msg" {
		t.Errorf("Required: got %v, want [msg]", got.Required)
	}
	prop, ok := got.Parameters["msg"]
	if !ok {
		t.Error("Parameters missing 'msg' key")
	} else if prop.Type != "string" {
		t.Errorf("Parameters[msg].Type = %q, want %q", prop.Type, "string")
	}
}

func TestCustomToolRegistry_LoadFromDir_empty(t *testing.T) {
	dir := t.TempDir()
	reg := NewCustomToolRegistry()
	if _, err := reg.LoadFromDir(dir); err != nil {
		t.Fatalf("LoadFromDir on empty dir returned error: %v", err)
	}
	if tools := reg.All(); len(tools) != 0 {
		t.Errorf("expected 0 tools, got %d", len(tools))
	}
}

func TestCustomToolRegistry_LoadFromDir_nonexistent(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "does_not_exist")
	reg := NewCustomToolRegistry()
	if _, err := reg.LoadFromDir(dir); err != nil {
		t.Fatalf("LoadFromDir on nonexistent dir should return nil, got: %v", err)
	}
}

func TestCustomToolRegistry_LoadFromDir_invalidJSON(t *testing.T) {
	dir := t.TempDir()

	// Write bad JSON.
	if err := os.WriteFile(filepath.Join(dir, "bad.json"), []byte("{not valid json"), 0o644); err != nil {
		t.Fatalf("WriteFile error: %v", err)
	}
	// Write a valid tool alongside it.
	valid := &CustomToolDef{Name: "good_tool", Command: "echo ok"}
	if err := SaveTool(dir, valid); err != nil {
		t.Fatalf("SaveTool error: %v", err)
	}

	reg := NewCustomToolRegistry()
	if _, err := reg.LoadFromDir(dir); err != nil {
		t.Fatalf("LoadFromDir returned unexpected error: %v", err)
	}

	// bad.json is skipped with a warning; good_tool is still registered.
	if reg.Find("good_tool") == nil {
		t.Error("expected good_tool to be registered")
	}
}
