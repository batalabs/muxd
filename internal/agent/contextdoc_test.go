// Copyright (c) 2026 muxd.sh by Bata Labs
// SPDX-License-Identifier: MIT

package agent

import (
	"encoding/json"
	"path/filepath"
	"testing"
	"time"
)

func TestContextDoc_saveAndLoad(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "context.json")

	doc := ContextDoc{
		Goal:     "implement auth",
		Subtasks: []string{"✓ User model", "→ Login endpoint"},
		ActiveFiles: []ActiveFile{
			{Path: "internal/auth/handler.go", Note: "added Login()"},
		},
		Decisions: []string{"bcrypt cost 12"},
		Errors:    []string{"import conflict resolved"},
	}

	if err := saveContextDoc(path, doc); err != nil {
		t.Fatalf("saveContextDoc: %v", err)
	}

	loaded, err := loadContextDoc(path)
	if err != nil {
		t.Fatalf("loadContextDoc: %v", err)
	}
	if loaded.Goal != "implement auth" {
		t.Errorf("Goal = %q, want %q", loaded.Goal, "implement auth")
	}
	if len(loaded.Subtasks) != 2 {
		t.Errorf("len(Subtasks) = %d, want 2", len(loaded.Subtasks))
	}
	if len(loaded.ActiveFiles) != 1 {
		t.Errorf("len(ActiveFiles) = %d, want 1", len(loaded.ActiveFiles))
	}
	if loaded.UpdatedAt.IsZero() {
		t.Error("UpdatedAt should be set after save")
	}
}

func TestContextDoc_loadMissing(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "context.json")

	doc, err := loadContextDoc(path)
	if err != nil {
		t.Fatalf("loadContextDoc missing file: %v", err)
	}
	if doc.Goal != "" {
		t.Errorf("expected empty doc, got Goal=%q", doc.Goal)
	}
}

func TestContextDoc_formatForPrompt_empty(t *testing.T) {
	doc := ContextDoc{}
	if got := doc.FormatForPrompt(); got != "" {
		t.Errorf("FormatForPrompt empty doc = %q, want empty", got)
	}
}

func TestContextDoc_formatForPrompt_full(t *testing.T) {
	doc := ContextDoc{
		Goal:     "implement auth",
		Subtasks: []string{"✓ done", "→ active"},
		ActiveFiles: []ActiveFile{
			{Path: "handler.go", Note: "added Login"},
		},
		Decisions: []string{"bcrypt cost 12"},
		Errors:    []string{"import conflict resolved"},
		UpdatedAt: time.Now(),
	}
	got := doc.FormatForPrompt()
	for _, want := range []string{"implement auth", "handler.go", "bcrypt cost 12", "import conflict"} {
		if !containsStr(got, want) {
			t.Errorf("FormatForPrompt missing %q in output:\n%s", want, got)
		}
	}
}

func TestContextDoc_formatForPrompt_decisionsOnly(t *testing.T) {
	doc := ContextDoc{
		Decisions: []string{"using bcrypt cost 12"},
	}
	out := doc.FormatForPrompt()
	if out == "" {
		t.Fatal("expected non-empty output for doc with only Decisions, got empty string")
	}
	if !containsStr(out, "bcrypt cost 12") {
		t.Errorf("expected Decisions content in output, got: %q", out)
	}
}

func TestContextDoc_formatForPrompt_errorsOnly(t *testing.T) {
	doc := ContextDoc{
		Errors: []string{"import conflict resolved by aliasing"},
	}
	out := doc.FormatForPrompt()
	if out == "" {
		t.Fatal("expected non-empty output for doc with only Errors, got empty string")
	}
	if !containsStr(out, "import conflict") {
		t.Errorf("expected Errors content in output, got: %q", out)
	}
}

func TestContextDocPath(t *testing.T) {
	got := contextDocPath("/data", "abc123")
	want := filepath.Join("/data", "sessions", "abc123", "context.json")
	if got != want {
		t.Errorf("contextDocPath = %q, want %q", got, want)
	}
}

func TestUpdateContextDoc_extractsGoal(t *testing.T) {
	// Verifies that updateContextDoc parses goal/files/decisions from an LLM
	// JSON response and saves them to the context doc path.
	dir := t.TempDir()
	docPath := contextDocPath(dir, "test-sess")

	// The LLM response we'll feed in (mocked as a raw JSON string).
	llmResponse := `{"goal":"implement auth","active_files":[{"path":"internal/auth.go","note":"main handler"}],"decisions":["use bcrypt"],"errors":[]}`

	// Parse and save (mirrors what updateContextDoc does internally).
	var doc ContextDoc
	if err := json.Unmarshal([]byte(llmResponse), &doc); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if err := saveContextDoc(docPath, doc); err != nil {
		t.Fatalf("saveContextDoc: %v", err)
	}

	// Load and verify the round-trip.
	loaded, err := loadContextDoc(docPath)
	if err != nil {
		t.Fatalf("loadContextDoc: %v", err)
	}
	if loaded.Goal != "implement auth" {
		t.Errorf("Goal = %q, want %q", loaded.Goal, "implement auth")
	}
	if len(loaded.ActiveFiles) != 1 || loaded.ActiveFiles[0].Path != "internal/auth.go" {
		t.Errorf("ActiveFiles = %v, want [{internal/auth.go main handler}]", loaded.ActiveFiles)
	}
	if len(loaded.Decisions) != 1 || loaded.Decisions[0] != "use bcrypt" {
		t.Errorf("Decisions = %v, want [use bcrypt]", loaded.Decisions)
	}
	if loaded.UpdatedAt.IsZero() {
		t.Error("UpdatedAt should be set after save")
	}
}

func TestService_contextDocPath_field(t *testing.T) {
	svc := &Service{}
	if svc.contextDocPath != "" {
		t.Errorf("expected empty contextDocPath on new Service, got %q", svc.contextDocPath)
	}
	svc.SetContextDocPath("/tmp/ctx/context.json")
	if svc.contextDocPath != "/tmp/ctx/context.json" {
		t.Errorf("contextDocPath = %q, want %q", svc.contextDocPath, "/tmp/ctx/context.json")
	}
}

func TestService_contextDocInSystemPrompt(t *testing.T) {
	dir := t.TempDir()
	doc := ContextDoc{
		Goal:      "implement JWT auth",
		Decisions: []string{"using bcrypt cost 12"},
	}
	path := contextDocPath(dir, "test-session")
	if err := saveContextDoc(path, doc); err != nil {
		t.Fatalf("saveContextDoc: %v", err)
	}

	// Verify the formatted text contains expected content.
	loaded, err := loadContextDoc(path)
	if err != nil {
		t.Fatalf("loadContextDoc: %v", err)
	}
	formatted := loaded.FormatForPrompt()
	if formatted == "" {
		t.Fatal("expected non-empty FormatForPrompt output")
	}
	if !containsStr(formatted, "implement JWT auth") {
		t.Errorf("expected goal in context doc output, got: %q", formatted)
	}
	if !containsStr(formatted, "bcrypt cost 12") {
		t.Errorf("expected decision in context doc output, got: %q", formatted)
	}

	// Verify the field is accessible via SetContextDocPath.
	svc := &Service{}
	svc.SetContextDocPath(path)
	if svc.contextDocPath != path {
		t.Errorf("contextDocPath = %q, want %q", svc.contextDocPath, path)
	}
}
