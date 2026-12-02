// Copyright (c) 2026 muxd.sh by Bata Labs
// SPDX-License-Identifier: MIT

package roles

import (
	"bytes"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/batalabs/muxd/internal/daemon"
	"github.com/batalabs/muxd/internal/mcp"
)

const workerMCPProject = `{"mcpServers":{"tool":{"command":"muxd-test-no-such-command","args":["--key","${SOME_SECRET}"]},
"bad":{"command":"x\u001b[31mred"}}}`

// workerMCPProjectDir writes a project .mcp.json and makes it the worker
// workspace for one test.
func workerMCPProjectDir(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, mcp.ProjectConfigName), []byte(workerMCPProject), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("MUXD_WORKER_WORKSPACE", dir)
	return dir
}

// withRunningWorker makes findRunningWorker return srv (nil: no worker).
func withRunningWorker(t *testing.T, srv *daemon.Server) {
	t.Helper()
	prev := findRunningWorker
	t.Cleanup(func() { findRunningWorker = prev })
	if srv == nil {
		findRunningWorker = func() *daemon.DaemonClient { return nil }
		return
	}
	ts := httptest.NewServer(srv.Handler())
	t.Cleanup(ts.Close)
	findRunningWorker = func() *daemon.DaemonClient {
		dc := daemon.NewDaemonClient(0)
		dc.SetBaseURL(ts.URL)
		dc.SetAuthToken(srv.AuthToken())
		return dc
	}
}

func runWorkerMCP(t *testing.T, args ...string) (int, string, string) {
	t.Helper()
	var out, errOut bytes.Buffer
	code := RunWorkerMCP(args, &out, &errOut)
	return code, out.String(), errOut.String()
}

func TestRunWorkerMCP(t *testing.T) {
	tests := []struct {
		name      string
		worker    bool
		args      [][]string // commands run in order; the last one is checked
		wantCode  int
		wantOut   []string
		wantTrust string
	}{
		{name: "list without a worker shows the pending servers", args: [][]string{nil}, wantOut: []string{
			"No worker is running", "waiting for approval", "muxd-test-no-such-command --key ${SOME_SECRET}",
			"uses environment variables: SOME_SECRET", "muxd worker mcp allow"}},
		{name: "allow without a worker records trust", args: [][]string{{"allow"}},
			wantOut: []string{"Allowed:", "next time a worker opens"}, wantTrust: mcp.TrustAllow},
		{name: "deny without a worker records the denial", args: [][]string{{"deny"}},
			wantOut: []string{"Not allowed:", "won't ask again"}, wantTrust: mcp.TrustDeny},
		{name: "list after deny says so", args: [][]string{{"deny"}, {"list"}},
			wantOut: []string{"Status: not allowed"}, wantTrust: mcp.TrustDeny},
		{name: "list asks the running worker", worker: true, args: [][]string{{"list"}},
			wantOut: []string{"Status: waiting for approval"}},
		{name: "deny goes through the running worker", worker: true, args: [][]string{{"deny"}},
			wantOut: []string{"Not allowed:"}, wantTrust: mcp.TrustDeny},
		{name: "allow goes through the running worker", worker: true, args: [][]string{{"allow"}},
			wantOut: []string{"The worker is starting its MCP servers (2)"}, wantTrust: mcp.TrustAllow},
		{name: "unknown action is a usage error", args: [][]string{{"maybe"}}, wantCode: 2},
		{name: "extra arguments are a usage error", args: [][]string{{"allow", "now"}}, wantCode: 2},
		{name: "help prints usage", args: [][]string{{"--help"}}, wantOut: []string{"Usage: muxd worker mcp"}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			dir := workerMCPProjectDir(t)
			if tc.worker {
				srv := daemon.NewServer(nil, "", "", "", nil, nil)
				srv.SetQuiet(true)
				srv.SetPairedWorkspace(dir)
				withRunningWorker(t, srv)
			} else {
				withRunningWorker(t, nil)
			}
			var code int
			var out string
			for _, args := range tc.args {
				code, out, _ = runWorkerMCP(t, args...)
			}
			if code != tc.wantCode {
				t.Fatalf("exit code = %d, want %d\n%s", code, tc.wantCode, out)
			}
			for _, want := range tc.wantOut {
				if !strings.Contains(out, want) {
					t.Errorf("output lacks %q:\n%s", want, out)
				}
			}
			if strings.Contains(out, "\x1b") {
				t.Errorf("output contains an escape sequence from the config:\n%q", out)
			}
			p, err := mcp.ReadProjectConfig(dir)
			if err != nil {
				t.Fatal(err)
			}
			if p.Trust != tc.wantTrust {
				t.Fatalf("trust = %q, want %q", p.Trust, tc.wantTrust)
			}
		})
	}
}

func TestRunWorkerMCP_noProjectConfig(t *testing.T) {
	t.Setenv("MUXD_WORKER_WORKSPACE", t.TempDir())
	withRunningWorker(t, nil)
	if code, out, _ := runWorkerMCP(t); code != 0 || !strings.Contains(out, "no MCP servers") {
		t.Fatalf("list = %d %q", code, out)
	}
	if code, _, errOut := runWorkerMCP(t, "allow"); code != 1 || !strings.Contains(errOut, "no MCP servers") {
		t.Fatalf("allow = %d %q", code, errOut)
	}
}
