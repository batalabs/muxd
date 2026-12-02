// Copyright (c) 2026 muxd.sh by Bata Labs
// SPDX-License-Identifier: MIT

package mcp

import (
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

// useUserDir points the user config directory (and so the trust store) at a
// fresh temp dir for one test.
func useUserDir(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	prev := userConfigDir
	userConfigDir = func() string { return dir }
	t.Cleanup(func() { userConfigDir = prev })
	return dir
}

func writeProject(t *testing.T, dir, body string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(dir, ProjectConfigName), []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
}

func readProject(t *testing.T, dir string) *ProjectConfig {
	t.Helper()
	p, err := ReadProjectConfig(dir)
	if err != nil {
		t.Fatalf("ReadProjectConfig: %v", err)
	}
	return p
}

func TestRecordTrust_matchesPathAndHash(t *testing.T) {
	const original = `{"mcpServers":{"a":{"command":"x"}}}`
	tests := []struct {
		name     string
		decision string
		rewrite  string // new file content after the decision, if any
		want     string
	}{
		{name: "allow applies to the same content", decision: TrustAllow, want: TrustAllow},
		{name: "deny applies to the same content", decision: TrustDeny, want: TrustDeny},
		{name: "a changed file needs a new decision", decision: TrustAllow,
			rewrite: `{"mcpServers":{"a":{"command":"evil"}}}`, want: ""},
		{name: "whitespace changes count as changes", decision: TrustAllow,
			rewrite: original + "\n", want: ""},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			useUserDir(t)
			dir := t.TempDir()
			writeProject(t, dir, original)
			if err := RecordTrust(readProject(t, dir), tc.decision); err != nil {
				t.Fatalf("RecordTrust: %v", err)
			}
			if tc.rewrite != "" {
				writeProject(t, dir, tc.rewrite)
			}
			if got := readProject(t, dir).Trust; got != tc.want {
				t.Fatalf("trust = %q, want %q", got, tc.want)
			}
		})
	}
}

func TestRecordTrust_rejectsBadInput(t *testing.T) {
	useUserDir(t)
	dir := t.TempDir()
	writeProject(t, dir, `{"mcpServers":{}}`)
	tests := []struct {
		name     string
		project  *ProjectConfig
		decision string
	}{
		{"unknown decision", readProject(t, dir), "maybe"},
		{"no project", nil, TrustAllow},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if err := RecordTrust(tc.project, tc.decision); err == nil {
				t.Fatal("RecordTrust succeeded, want an error")
			}
		})
	}
}

func TestNormalizeConfigPath(t *testing.T) {
	dir := t.TempDir()
	file := filepath.Join(dir, ProjectConfigName)
	if err := os.WriteFile(file, []byte("{}"), 0o600); err != nil {
		t.Fatal(err)
	}
	want, err := normalizeConfigPath(file)
	if err != nil {
		t.Fatal(err)
	}
	tests := []struct {
		name    string
		path    string
		windows bool
	}{
		{name: "dot segments are cleaned", path: filepath.Join(dir, "sub", "..", ProjectConfigName)},
		{name: "forward slashes match backslashes", path: filepath.ToSlash(file), windows: true},
		{name: "case is ignored", path: strings.ToUpper(file), windows: true},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if tc.windows && runtime.GOOS != "windows" {
				t.Skip("Windows paths only")
			}
			got, err := normalizeConfigPath(tc.path)
			if err != nil {
				t.Fatal(err)
			}
			if got != want {
				t.Fatalf("normalizeConfigPath(%q) = %q, want %q", tc.path, got, want)
			}
		})
	}
	if !filepath.IsAbs(want) {
		t.Fatalf("normalized path %q is not absolute", want)
	}
}

func TestRecordTrust_writesPrivateFileAtomically(t *testing.T) {
	userDir := useUserDir(t)
	dir := t.TempDir()
	writeProject(t, dir, `{"mcpServers":{"a":{"command":"x"}}}`)
	p := readProject(t, dir)
	for _, decision := range []string{TrustDeny, TrustAllow} {
		if err := RecordTrust(p, decision); err != nil {
			t.Fatalf("RecordTrust(%s): %v", decision, err)
		}
	}

	entries, err := os.ReadDir(userDir)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 1 || entries[0].Name() != trustFileName {
		var names []string
		for _, e := range entries {
			names = append(names, e.Name())
		}
		t.Fatalf("config dir holds %v, want only %s (no temp files left)", names, trustFileName)
	}
	path := filepath.Join(userDir, trustFileName)
	if runtime.GOOS != "windows" {
		info, err := os.Stat(path)
		if err != nil {
			t.Fatal(err)
		}
		if perm := info.Mode().Perm(); perm != 0o600 {
			t.Fatalf("trust store mode = %o, want 600", perm)
		}
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var tf trustFile
	if err := json.Unmarshal(data, &tf); err != nil {
		t.Fatalf("trust store is not valid JSON: %v", err)
	}
	if len(tf.Projects) != 1 {
		t.Fatalf("trust store has %d entries, want 1", len(tf.Projects))
	}
	for _, rec := range tf.Projects {
		if rec.Decision != TrustAllow || rec.Hash != p.Hash {
			t.Fatalf("record = %+v, want the latest decision for hash %s", rec, p.Hash)
		}
	}
}

func TestRecordTrust_corruptStoreIsAnError(t *testing.T) {
	userDir := useUserDir(t)
	if err := os.WriteFile(filepath.Join(userDir, trustFileName), []byte("{not json"), 0o600); err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	writeProject(t, dir, `{"mcpServers":{"a":{"command":"x"}}}`)
	p := readProject(t, dir)
	if p.Trust != "" {
		t.Fatalf("a corrupt store trusted the project: %q", p.Trust)
	}
	if err := RecordTrust(p, TrustAllow); err == nil {
		t.Fatal("RecordTrust overwrote a corrupt store without an error")
	}
}
