// Copyright (c) 2026 muxd.sh by Bata Labs
// SPDX-License-Identifier: MIT

package daemon

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"testing"

	mcpsdk "github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/batalabs/muxd/internal/config"
	"github.com/batalabs/muxd/internal/mcp"
)

// fakeMCPEnv makes the test binary act as a stdio MCP server (see TestMain):
// it appends its arguments to the file named by fakeMCPMarkerEnv, then
// serves one tool, "ping".
const (
	fakeMCPEnv       = "MUXD_TEST_FAKE_MCP"
	fakeMCPMarkerEnv = "MUXD_TEST_FAKE_MCP_MARKER"
	testSecret       = "s3cret-from-env"
)

func runFakeMCPServer() int {
	f, err := os.OpenFile(os.Getenv(fakeMCPMarkerEnv), os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		return 1
	}
	fmt.Fprintln(f, strings.Join(os.Args[1:], " "))
	f.Close()
	server := mcpsdk.NewServer(&mcpsdk.Implementation{Name: "fake", Version: "1.0"}, nil)
	server.AddTool(&mcpsdk.Tool{Name: "ping", InputSchema: map[string]any{"type": "object"}},
		func(context.Context, *mcpsdk.CallToolRequest) (*mcpsdk.CallToolResult, error) {
			return &mcpsdk.CallToolResult{Content: []mcpsdk.Content{&mcpsdk.TextContent{Text: "pong"}}}, nil
		})
	if err := server.Run(context.Background(), &mcpsdk.StdioTransport{}); err != nil {
		return 1
	}
	return 0
}

// trustFixture is a worker whose project folder holds a .mcp.json with a
// stdio server (this test binary) and an HTTP server, both referencing
// MUXD_TEST_SECRET, and whose user config holds one more stdio server.
type trustFixture struct {
	srv           *Server
	project       string
	projectMarker string
	userMarker    string
	httpHits      *atomic.Int32
	httpPaths     chan string
}

func newTrustFixture(t *testing.T) *trustFixture {
	t.Helper()
	t.Setenv("MUXD_TEST_SECRET", testSecret)
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	f := &trustFixture{project: t.TempDir(), httpHits: &atomic.Int32{}, httpPaths: make(chan string, 16)}
	markers := t.TempDir()
	f.projectMarker = filepath.Join(markers, "project.txt")
	f.userMarker = filepath.Join(markers, "user.txt")

	web := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		f.httpHits.Add(1)
		select {
		case f.httpPaths <- r.URL.Path:
		default:
		}
		http.Error(w, "not an MCP server", http.StatusNotFound)
	}))
	t.Cleanup(web.Close)

	stdio := func(marker string, args ...string) map[string]any {
		return map[string]any{"command": exe, "args": args,
			"env": map[string]string{fakeMCPEnv: "1", fakeMCPMarkerEnv: marker}}
	}
	writeJSONFile(t, filepath.Join(f.project, mcp.ProjectConfigName), map[string]any{"mcpServers": map[string]any{
		"proj": stdio(f.projectMarker, "--key", "${MUXD_TEST_SECRET}"),
		"web":  map[string]any{"type": "http", "url": web.URL + "/${MUXD_TEST_SECRET}"},
	}})
	userConfig := filepath.Join(config.ConfigDir(), "mcp.json")
	writeJSONFile(t, userConfig, map[string]any{"mcpServers": map[string]any{"usr": stdio(f.userMarker, "user")}})
	t.Cleanup(func() { _ = os.Remove(userConfig) })

	f.srv, _ = newTestServer(t)
	f.srv.quiet = true
	f.srv.pairedWorkspace = f.project
	t.Cleanup(f.stop)
	return f
}

// stop ends every MCP server process the fixture's worker started.
func (f *trustFixture) stop() {
	f.srv.mcpTrust.stop()
	f.srv.mu.Lock()
	mgr := f.srv.mcpManager
	f.srv.mu.Unlock()
	if mgr != nil {
		mgr.StopAll()
	}
}

func writeJSONFile(t *testing.T, path string, v any) {
	t.Helper()
	data, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, data, 0o600); err != nil {
		t.Fatal(err)
	}
}

// markerLines returns the argument lines a fake server recorded, one per start.
func markerLines(t *testing.T, path string) []string {
	t.Helper()
	data, err := os.ReadFile(path)
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		t.Fatal(err)
	}
	return strings.Split(strings.TrimSpace(string(data)), "\n")
}

func (f *trustFixture) do(t *testing.T, method, body string) (int, string) {
	t.Helper()
	req := newAuthedRequest(f.srv, method, "/api/mcp/trust", strings.NewReader(body))
	rec := httptest.NewRecorder()
	f.srv.Handler().ServeHTTP(rec, req)
	return rec.Code, rec.Body.String()
}

func (f *trustFixture) summary(t *testing.T) MCPTrustSummary {
	t.Helper()
	code, body := f.do(t, http.MethodGet, "")
	if code != http.StatusOK {
		t.Fatalf("GET /api/mcp/trust = %d %s", code, body)
	}
	if strings.Contains(body, testSecret) {
		t.Fatalf("the trust summary contains the secret value: %s", body)
	}
	var s MCPTrustSummary
	if err := json.Unmarshal([]byte(body), &s); err != nil {
		t.Fatal(err)
	}
	return s
}

func (f *trustFixture) decide(t *testing.T, hash, decision string) int {
	t.Helper()
	code, _ := f.do(t, http.MethodPost, fmt.Sprintf(`{"hash":%q,"decision":%q}`, hash, decision))
	f.srv.mcpTrust.starts.Wait()
	return code
}

func (f *trustFixture) toolNames() []string {
	f.srv.mu.Lock()
	mgr := f.srv.mcpManager
	f.srv.mu.Unlock()
	if mgr == nil {
		return nil
	}
	return mgr.ToolNames()
}

func TestInitMCP_untrustedProjectStartsNothing(t *testing.T) {
	f := newTrustFixture(t)
	f.srv.initMCP()

	if got := markerLines(t, f.projectMarker); got != nil {
		t.Fatalf("the unreviewed project server ran with %q", got)
	}
	if n := f.httpHits.Load(); n != 0 {
		t.Fatalf("the unreviewed HTTP server was contacted %d times", n)
	}
	if got := markerLines(t, f.userMarker); len(got) != 1 || got[0] != "user" {
		t.Fatalf("user server marker = %q, want one start", got)
	}
	if names := f.toolNames(); !slices.Equal(names, []string{"mcp__usr__ping"}) {
		t.Fatalf("tools = %v, want only the user server's", names)
	}

	s := f.summary(t)
	if s.Pending == nil || s.Running {
		t.Fatalf("summary = %+v, want a pending, stopped project config", s)
	}
	var proj mcp.ServerSummary
	for _, sv := range s.Pending.Servers {
		if sv.Name == "proj" {
			proj = sv
		}
	}
	if !slices.Equal(proj.Args, []string{"--key", "${MUXD_TEST_SECRET}"}) || !slices.Equal(proj.EnvVars, []string{"MUXD_TEST_SECRET"}) {
		t.Fatalf("proj summary = %+v, want unexpanded args and the variable name", proj)
	}

	rec := httptest.NewRecorder()
	f.srv.Handler().ServeHTTP(rec, newAuthedRequest(f.srv, http.MethodGet, "/api/sessions/s1/status", nil))
	var status SessionStatus
	if err := json.Unmarshal(rec.Body.Bytes(), &status); err != nil || !status.MCPTrustPending {
		t.Fatalf("session status = %s (%v), want mcp_trust_pending", rec.Body.String(), err)
	}
}

func TestDecideMCPTrust_allowStartsServers(t *testing.T) {
	f := newTrustFixture(t)
	f.srv.initMCP()
	hash := f.summary(t).Pending.Hash

	for i := 0; i < 2; i++ { // a repeated allow must not start the servers twice
		if code := f.decide(t, hash, mcp.TrustAllow); code != http.StatusOK {
			t.Fatalf("allow #%d = %d", i+1, code)
		}
	}
	if got := markerLines(t, f.projectMarker); len(got) != 1 || got[0] != "--key "+testSecret {
		t.Fatalf("project server marker = %q, want one start with the expanded secret", got)
	}
	select {
	case path := <-f.httpPaths:
		if path != "/"+testSecret {
			t.Fatalf("HTTP server path = %q, want the expanded secret", path)
		}
	default:
		t.Fatal("the allowed HTTP server was never contacted")
	}
	if names := f.toolNames(); !slices.Contains(names, "mcp__proj__ping") || !slices.Contains(names, "mcp__usr__ping") {
		t.Fatalf("tools = %v, want the project and user servers' tools", names)
	}
	if s := f.summary(t); s.Pending != nil || !s.Running || s.Project.Trust != mcp.TrustAllow {
		t.Fatalf("summary after allow = %+v", s)
	}

	// A new worker on the same project starts the allowed servers at once.
	f.stop()
	next, _ := newTestServer(t)
	next.quiet, next.pairedWorkspace = true, f.project
	t.Cleanup((&trustFixture{srv: next}).stop)
	next.initMCP()
	if got := markerLines(t, f.projectMarker); len(got) != 2 {
		t.Fatalf("project server starts = %q, want a second start on the new worker", got)
	}
}

func TestDecideMCPTrust_denyPersists(t *testing.T) {
	f := newTrustFixture(t)
	hash := f.summary(t).Pending.Hash
	if code := f.decide(t, hash, mcp.TrustDeny); code != http.StatusOK {
		t.Fatalf("deny = %d", code)
	}
	if s := f.summary(t); s.Pending != nil || s.Project.Trust != mcp.TrustDeny {
		t.Fatalf("summary after deny = %+v, want no pending config", s)
	}
	// A restarted worker still does not ask and does not start the servers.
	next, _ := newTestServer(t)
	next.quiet, next.pairedWorkspace = true, f.project
	t.Cleanup((&trustFixture{srv: next}).stop)
	next.initMCP()
	if next.mcpTrustPending() || markerLines(t, f.projectMarker) != nil {
		t.Fatal("a denied project config is pending again or ran after a restart")
	}
	// Changing the file asks again.
	writeJSONFile(t, filepath.Join(f.project, mcp.ProjectConfigName), map[string]any{"mcpServers": map[string]any{"x": map[string]any{"command": "y"}}})
	if !next.mcpTrustPending() {
		t.Fatal("a changed project config is not pending")
	}
}

func TestDecideMCPTrust_rejectsStaleOrBadRequests(t *testing.T) {
	tests := []struct {
		name   string
		body   func(hash string) string
		change bool // rewrite the file between review and decision
		want   int
	}{
		{name: "unknown hash", body: func(string) string { return `{"hash":"abc","decision":"allow"}` }, want: http.StatusConflict},
		{name: "file changed after review", change: true,
			body: func(h string) string { return `{"hash":"` + h + `","decision":"allow"}` }, want: http.StatusConflict},
		{name: "unknown decision", body: func(h string) string { return `{"hash":"` + h + `","decision":"yes"}` }, want: http.StatusBadRequest},
		{name: "missing hash", body: func(string) string { return `{"decision":"allow"}` }, want: http.StatusBadRequest},
		{name: "not JSON", body: func(string) string { return `{` }, want: http.StatusBadRequest},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			f := newTrustFixture(t)
			hash := f.summary(t).Pending.Hash
			if tc.change {
				path := filepath.Join(f.project, mcp.ProjectConfigName)
				data, err := os.ReadFile(path)
				if err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(path, append(data, ' '), 0o600); err != nil {
					t.Fatal(err)
				}
			}
			if code, body := f.do(t, http.MethodPost, tc.body(hash)); code != tc.want {
				t.Fatalf("POST = %d %s, want %d", code, body, tc.want)
			}
			f.srv.mcpTrust.starts.Wait()
			if got := markerLines(t, f.projectMarker); got != nil {
				t.Fatalf("a rejected decision started the project server: %q", got)
			}
			if p, _ := f.srv.projectMCPConfig(); p.Trust != "" {
				t.Fatalf("a rejected decision was recorded: %q", p.Trust)
			}
		})
	}
}

func TestMCPTrustRoutes_requireAuth(t *testing.T) {
	srv, _ := newTestServer(t)
	tests := []struct {
		name   string
		method string
		token  string
	}{
		{"GET without a token", http.MethodGet, ""},
		{"GET with a wrong token", http.MethodGet, "wrong"},
		{"POST without a token", http.MethodPost, ""},
		{"POST with a wrong token", http.MethodPost, "wrong"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			req := httptest.NewRequest(tc.method, "/api/mcp/trust", strings.NewReader(`{"hash":"x","decision":"allow"}`))
			if tc.token != "" {
				req.Header.Set("Authorization", "Bearer "+tc.token)
			}
			rec := httptest.NewRecorder()
			srv.Handler().ServeHTTP(rec, req)
			if rec.Code != http.StatusUnauthorized {
				t.Fatalf("%s = %d, want 401", tc.name, rec.Code)
			}
		})
	}
}

func TestDaemonClient_MCPTrust(t *testing.T) {
	f := newTrustFixture(t)
	ts := httptest.NewServer(f.srv.Handler())
	t.Cleanup(ts.Close)
	dc := NewDaemonClient(0)
	dc.SetBaseURL(ts.URL)
	dc.SetAuthToken(f.srv.AuthToken())

	got, err := dc.GetMCPTrust()
	if err != nil || got.Pending == nil {
		t.Fatalf("GetMCPTrust = %+v, %v", got, err)
	}
	if err := dc.DecideMCPTrust("stale", mcp.TrustDeny); err != ErrMCPTrustStale {
		t.Fatalf("stale decision error = %v, want ErrMCPTrustStale", err)
	}
	if err := dc.DecideMCPTrust(got.Pending.Hash, mcp.TrustDeny); err != nil {
		t.Fatalf("DecideMCPTrust: %v", err)
	}
	if got, err := dc.GetMCPTrust(); err != nil || got.Pending != nil || got.Project.Trust != mcp.TrustDeny {
		t.Fatalf("after deny GetMCPTrust = %+v, %v", got, err)
	}
}
