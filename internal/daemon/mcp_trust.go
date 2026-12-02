// Copyright (c) 2026 muxd.sh by Bata Labs
// SPDX-License-Identifier: MIT

package daemon

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"sync"

	"github.com/batalabs/muxd/internal/mcp"
)

// mcpTrustState tracks which project MCP servers this worker started.
type mcpTrustState struct {
	// loadMu serializes MCP startup and trust decisions, so a decision that
	// arrives while startup runs cannot start the same servers twice.
	loadMu sync.Mutex
	// starts tracks background starts after an allow, for Shutdown and tests.
	starts sync.WaitGroup

	mu          sync.Mutex
	startedHash string // hash of the project config whose servers run
	ctx         context.Context
	cancel      context.CancelFunc
}

// context returns the context MCP servers start under; stop cancels it.
func (t *mcpTrustState) context() context.Context {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.ctx == nil {
		t.ctx, t.cancel = context.WithCancel(context.Background())
	}
	return t.ctx
}

// stop cancels server starts in progress and waits for them to return, so
// none adds a server after Shutdown stops them all.
func (t *mcpTrustState) stop() {
	t.context()
	t.mu.Lock()
	t.cancel()
	t.mu.Unlock()
	t.starts.Wait()
}

func (t *mcpTrustState) started() string {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.startedHash
}

func (t *mcpTrustState) setStarted(hash string) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.startedHash = hash
}

// MCPTrustSummary is the worker's report on its project MCP config.
type MCPTrustSummary struct {
	// Pending is the project config while it waits for a decision.
	Pending *mcp.ProjectConfig `json:"pending"`
	// Project is the project config in any trust state.
	Project *mcp.ProjectConfig `json:"project"`
	// Running reports whether this project config's servers were started.
	Running bool `json:"running"`
}

// MCPTrustDecision is the body of POST /api/mcp/trust.
type MCPTrustDecision struct {
	Hash     string `json:"hash"`
	Decision string `json:"decision"` // mcp.TrustAllow or mcp.TrustDeny
}

func (s *Server) registerMCPTrustRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/mcp/trust", s.withAuth(s.handleGetMCPTrust))
	mux.HandleFunc("POST /api/mcp/trust", s.withAuth(s.handlePostMCPTrust))
}

// projectMCPConfig reads the project .mcp.json from the worker's project
// folder (the paired workspace on an enrolled worker).
func (s *Server) projectMCPConfig() (*mcp.ProjectConfig, error) {
	dir, err := s.fsRoot()
	if err != nil {
		return nil, err
	}
	return mcp.ReadProjectConfig(dir)
}

// mcpTrustPending reports whether the project MCP config waits for a
// decision. It is safe to show to anyone who can see the session, because
// it carries no commands.
func (s *Server) mcpTrustPending() bool {
	p, err := s.projectMCPConfig()
	return err == nil && p.Pending()
}

// loadMCPConfig loads the MCP configuration for the worker's project: user
// servers plus project servers the user allowed.
func (s *Server) loadMCPConfig() (mcp.MCPConfig, error) {
	cwd, _ := s.fsRoot() // the paired workspace on an enrolled worker
	return mcp.LoadMCPConfig(cwd)
}

// initMCP starts the user's MCP servers and the project's, if the user
// allowed the project config. An unreviewed project config starts nothing;
// the worker waits for a decision through POST /api/mcp/trust or
// `muxd worker mcp`.
func (s *Server) initMCP() {
	s.mcpTrust.loadMu.Lock()
	defer s.mcpTrust.loadMu.Unlock()
	cwd, _ := s.fsRoot()
	res, err := mcp.Load(cwd)
	if err != nil {
		s.errorf("mcp: config error: %v", err)
		return
	}
	if p := res.Project; p.Pending() {
		s.warnf("mcp: %s is waiting for approval (MCP servers: %d)", p.Path, len(p.Servers))
		if !s.quiet {
			fmt.Fprintf(os.Stderr, "mcp: the MCP servers in %s have not been approved; run muxd worker mcp to review them\n", p.Path)
		}
	}
	if len(res.Config.MCPServers) == 0 {
		return
	}
	mgr := s.ensureMCPManager()
	if err := mgr.StartAll(s.mcpTrust.context(), res.Config); err != nil {
		s.errorf("mcp: startup error: %v", err)
	}
	if res.Project != nil && res.Project.Trust == mcp.TrustAllow {
		s.mcpTrust.setStarted(res.Project.Hash)
	}
	names := mgr.ToolNames()
	if len(names) > 0 && !s.quiet {
		fmt.Fprintf(os.Stderr, "mcp: %d tools from %d servers\n", len(names), len(res.Config.MCPServers))
	}
}

// ensureMCPManager returns the worker's MCP manager, creating it and handing
// it to open sessions on first use. Agents read the manager's tool list on
// every turn, so servers added later reach new turns without a restart.
func (s *Server) ensureMCPManager() *mcp.Manager {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.mcpManager == nil {
		s.mcpManager = mcp.NewManager()
		for _, ag := range s.agents {
			ag.SetMCPManager(s.mcpManager)
		}
	}
	return s.mcpManager
}

func (s *Server) handleGetMCPTrust(w http.ResponseWriter, r *http.Request) {
	p, err := s.projectMCPConfig()
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}
	resp := MCPTrustSummary{Project: p}
	if p.Pending() {
		resp.Pending = p
	}
	resp.Running = p != nil && p.Hash == s.mcpTrust.started()
	writeJSON(w, http.StatusOK, resp)
}

func (s *Server) handlePostMCPTrust(w http.ResponseWriter, r *http.Request) {
	var req MCPTrustDecision
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid JSON body"})
		return
	}
	if req.Hash == "" || (req.Decision != mcp.TrustAllow && req.Decision != mcp.TrustDeny) {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": `hash and a decision of "allow" or "deny" are required`})
		return
	}
	status, err := s.decideMCPTrust(req.Hash, req.Decision)
	if err != nil {
		writeJSON(w, status, map[string]string{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"decision": req.Decision})
}

// decideMCPTrust records a decision for the project config that hashes to
// hash and, for allow, starts its servers in the background. It returns 409
// when the file changed since the caller reviewed it.
func (s *Server) decideMCPTrust(hash, decision string) (int, error) {
	p, err := s.projectMCPConfig()
	if err != nil {
		return http.StatusInternalServerError, err
	}
	if p == nil || p.Hash != hash {
		return http.StatusConflict, fmt.Errorf("the project MCP config changed since it was reviewed; review it again")
	}
	if err := mcp.RecordTrust(p, decision); err != nil {
		return http.StatusInternalServerError, err
	}
	s.logf("mcp: %s %s (sha256 %s)", decision, p.Path, hash)
	if decision == mcp.TrustAllow {
		s.mcpTrust.starts.Add(1)
		go func() {
			defer s.mcpTrust.starts.Done()
			s.startTrustedProject(p)
		}()
	}
	return http.StatusOK, nil
}

// startTrustedProject starts the servers of an allowed project config unless
// they already run. Servers can take many seconds to start, so this runs
// outside the request.
func (s *Server) startTrustedProject(p *mcp.ProjectConfig) {
	s.mcpTrust.loadMu.Lock()
	defer s.mcpTrust.loadMu.Unlock()
	if s.mcpTrust.started() == p.Hash {
		return
	}
	cfg, err := p.Expanded()
	if err != nil {
		s.errorf("mcp: %s: %v", p.Path, err)
		return
	}
	ctx := s.mcpTrust.context()
	if ctx.Err() != nil {
		return // the worker is shutting down
	}
	if err := s.ensureMCPManager().StartAll(ctx, cfg); err != nil {
		s.errorf("mcp: startup error: %v", err)
	}
	s.mcpTrust.setStarted(p.Hash)
}
