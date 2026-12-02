// Copyright (c) 2026 muxd.sh by Bata Labs
// SPDX-License-Identifier: MIT

package daemon

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/batalabs/muxd/internal/mcp"
	"github.com/batalabs/muxd/internal/tools"
)

// pointGetwd makes the worker's process directory dir for one test.
func pointGetwd(t *testing.T, dir string) {
	t.Helper()
	prev := tools.Getwd
	tools.Getwd = func() (string, error) { return dir, nil }
	t.Cleanup(func() { tools.Getwd = prev })
}

func TestScheduledToolContext_usesProjectRoot(t *testing.T) {
	processDir, workspace := t.TempDir(), t.TempDir()
	tests := []struct {
		name   string
		paired string
		want   string
	}{
		{name: "enrolled worker uses the paired workspace", paired: workspace, want: workspace},
		{name: "local worker uses its working directory", paired: "", want: processDir},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			pointGetwd(t, processDir)
			srv, _ := newTestServer(t)
			srv.pairedWorkspace = tc.paired
			if got := srv.scheduledToolContext().Cwd; got != tc.want {
				t.Fatalf("scheduled tool cwd = %q, want %q", got, tc.want)
			}
		})
	}
}

func TestLoadMCPConfig_readsPairedWorkspace(t *testing.T) {
	processDir, workspace := t.TempDir(), t.TempDir()
	pointGetwd(t, processDir)
	write := func(dir, name string) {
		t.Helper()
		body := `{"mcpServers":{"` + name + `":{"command":"x"}}}`
		if err := os.WriteFile(filepath.Join(dir, ".mcp.json"), []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
		// Trust both, so only the folder choice decides what loads.
		p, err := mcp.ReadProjectConfig(dir)
		if err != nil {
			t.Fatal(err)
		}
		if err := mcp.RecordTrust(p, mcp.TrustAllow); err != nil {
			t.Fatal(err)
		}
	}
	write(processDir, "from-process-dir")
	write(workspace, "from-workspace")

	srv, _ := newTestServer(t)
	srv.pairedWorkspace = workspace
	cfg, err := srv.loadMCPConfig()
	if err != nil {
		t.Fatalf("loadMCPConfig: %v", err)
	}
	if _, ok := cfg.MCPServers["from-workspace"]; !ok {
		t.Errorf("paired workspace .mcp.json not loaded: %v", cfg.MCPServers)
	}
	if _, ok := cfg.MCPServers["from-process-dir"]; ok {
		t.Errorf("process directory .mcp.json loaded on an enrolled worker: %v", cfg.MCPServers)
	}
}

func TestConfigureAgent_detectsGitInProjectRoot(t *testing.T) {
	processDir, workspace := t.TempDir(), t.TempDir()
	tests := []struct {
		name   string
		paired string
		want   string
	}{
		{name: "enrolled worker checks the paired workspace", paired: workspace, want: workspace},
		{name: "local worker checks its working directory", paired: "", want: processDir},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			pointGetwd(t, processDir)
			srv, st := newTestServer(t)
			srv.SetAgentFactory(stubAgentFactory())
			srv.pairedWorkspace = tc.paired
			var gotDir string
			srv.SetDetectGitRepo(func(dir string) (string, bool) {
				gotDir = dir
				return "", false
			})
			sess, err := st.CreateSession(tc.want, "test-model")
			if err != nil {
				t.Fatal(err)
			}
			if _, err := srv.getOrCreateAgent(sess.ID); err != nil {
				t.Fatalf("getOrCreateAgent: %v", err)
			}
			if gotDir != tc.want {
				t.Fatalf("git detection ran in %q, want %q", gotDir, tc.want)
			}
		})
	}
}
