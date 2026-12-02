// Copyright (c) 2026 muxd.sh by Bata Labs
// SPDX-License-Identifier: MIT

package agent

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// contextDocUpdatePrompt is the system prompt used when updating the living
// context doc after a completed turn. The LLM is instructed to return a JSON
// object matching the ContextDoc fields with no surrounding markdown.
const contextDocUpdatePrompt = `Based on the conversation so far, extract the following in JSON format only (no markdown, no explanation):

{
  "goal": "the current main task being worked on (1 sentence)",
  "subtasks": ["next subtask", "..."],
  "active_files": [{"path": "path/to/file.go", "note": "why it's relevant"}],
  "decisions": ["important decision made", "..."],
  "errors": ["unresolved error or blocker if any"]
}

Be specific. Use exact file paths. Output ONLY the JSON object, nothing else.`

// ContextDoc captures the current task state. It is updated after every turn
// and injected into the system prompt so the agent always knows what it was
// doing, even after compaction drops message history.
type ContextDoc struct {
	Goal        string       `json:"goal"`
	Subtasks    []string     `json:"subtasks,omitempty"`
	ActiveFiles []ActiveFile `json:"active_files,omitempty"`
	Decisions   []string     `json:"decisions,omitempty"`
	Errors      []string     `json:"errors,omitempty"`
	UpdatedAt   time.Time    `json:"updated_at"`
}

// ActiveFile records a file being worked on and a note about what changed.
type ActiveFile struct {
	Path string `json:"path"`
	Note string `json:"note,omitempty"`
}

// ContextDocPath returns the file path for the per-session living context doc.
func ContextDocPath(dataDir, sessionID string) string {
	return filepath.Join(dataDir, "sessions", sessionID, "context.json")
}

// contextDocPath is an unexported alias for ContextDocPath used within the package.
func contextDocPath(dataDir, sessionID string) string {
	return ContextDocPath(dataDir, sessionID)
}

// loadContextDoc reads the context doc from disk.
// Returns an empty ContextDoc (no error) if the file does not exist.
func loadContextDoc(path string) (ContextDoc, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			return ContextDoc{}, nil
		}
		return ContextDoc{}, fmt.Errorf("reading context doc: %w", err)
	}
	var doc ContextDoc
	if err := json.Unmarshal(data, &doc); err != nil {
		return ContextDoc{}, fmt.Errorf("parsing context doc: %w", err)
	}
	return doc, nil
}

// saveContextDoc atomically writes the context doc to disk, setting UpdatedAt.
func saveContextDoc(path string, doc ContextDoc) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return fmt.Errorf("creating context doc dir: %w", err)
	}
	doc.UpdatedAt = time.Now().UTC()
	data, err := json.MarshalIndent(doc, "", "  ")
	if err != nil {
		return fmt.Errorf("marshaling context doc: %w", err)
	}
	data = append(data, '\n')
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, data, 0o600); err != nil {
		return fmt.Errorf("writing context doc: %w", err)
	}
	if err := os.Rename(tmp, path); err != nil {
		os.Remove(tmp)
		return fmt.Errorf("renaming context doc: %w", err)
	}
	return nil
}

// FormatForPrompt formats the context doc for injection into the system prompt.
// Returns "" if the doc has no meaningful content.
func (d ContextDoc) FormatForPrompt() string {
	if d.Goal == "" && len(d.ActiveFiles) == 0 && len(d.Subtasks) == 0 &&
		len(d.Decisions) == 0 && len(d.Errors) == 0 {
		return ""
	}
	var b strings.Builder
	b.WriteString("## Current Task Context\n")
	if d.Goal != "" {
		fmt.Fprintf(&b, "**Goal:** %s\n", d.Goal)
	}
	if len(d.Subtasks) > 0 {
		b.WriteString("**Subtasks:**\n")
		for _, s := range d.Subtasks {
			fmt.Fprintf(&b, "- %s\n", s)
		}
	}
	if len(d.ActiveFiles) > 0 {
		b.WriteString("**Active files:**\n")
		for _, f := range d.ActiveFiles {
			if f.Note != "" {
				fmt.Fprintf(&b, "- %s (%s)\n", f.Path, f.Note)
			} else {
				fmt.Fprintf(&b, "- %s\n", f.Path)
			}
		}
	}
	if len(d.Decisions) > 0 {
		b.WriteString("**Decisions:**\n")
		for _, dec := range d.Decisions {
			fmt.Fprintf(&b, "- %s\n", dec)
		}
	}
	if len(d.Errors) > 0 {
		b.WriteString("**Recent errors:**\n")
		for _, e := range d.Errors {
			fmt.Fprintf(&b, "- %s\n", e)
		}
	}
	return strings.TrimRight(b.String(), "\n")
}
