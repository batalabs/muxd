// Copyright (c) 2026 muxd.sh by Bata Labs
// SPDX-License-Identifier: MIT

package daemon

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	"encoding/hex"
	"errors"
	"fmt"
	"net"
	"net/http"
	"os"
	"runtime"
	"sync"
	"time"

	"github.com/batalabs/muxd/internal/agent"
	"github.com/batalabs/muxd/internal/config"
	"github.com/batalabs/muxd/internal/domain"
	"github.com/batalabs/muxd/internal/machine"
	"github.com/batalabs/muxd/internal/mcp"
	"github.com/batalabs/muxd/internal/provider"
	"github.com/batalabs/muxd/internal/store"
	"github.com/batalabs/muxd/internal/tools"
)

const (
	schedulerPollInterval = time.Minute
)

// sessionStopTimeout bounds how long deleting a session waits for its turn to stop.
var sessionStopTimeout = 30 * time.Second

// errSessionNotFound is returned when a session ID does not exist in the store.
var errSessionNotFound = errors.New("session not found")

// AgentFactory creates an agent.Service for a session.
type AgentFactory func(apiKey, modelID, modelLabel string, st *store.Store, sess *domain.Session, prov provider.Provider) *agent.Service

// DetectGitRepoFunc detects the git repo root if dir is inside one.
type DetectGitRepoFunc func(dir string) (string, bool)

type sessionAsk struct {
	sessionID string
	response  chan<- string
}

// Server is the HTTP daemon that wraps agent.Service for each session.
type Server struct {
	store      *store.Store
	apiKey     string
	modelID    string
	modelLabel string
	provider   provider.Provider
	prefs      *config.Preferences

	mu                sync.Mutex
	agents            map[string]*agent.Service // sessionID -> agent
	activeSubmissions map[string]*activeSubmission
	deleting          map[string]bool // sessions being deleted; new turns are refused
	askChans          map[string]sessionAsk
	broadcasters      *BroadcasterManager // SSE event broadcasters for reconnection

	port     int
	bindAddr string        // "localhost", "0.0.0.0", or specific IP
	ready    chan struct{} // closed once port is assigned in Start()
	server   *http.Server
	quiet    bool
	// cancelWaitOverride shortens how long a cancel waits for the turn (tests).
	cancelWaitOverride time.Duration
	token              string
	sched              *tools.ToolCallScheduler
	localRunToken      string
	hubToken           string // a shared Hub's own credential; see EnableHubToken
	executionEpoch     string
	localRuns          localRunManager

	newAgent        AgentFactory
	hostedProvider  provider.Provider
	closeHosted     func(string)
	pairedWorkspace string
	detectGitRepo   DetectGitRepoFunc
	mcpManager      *mcp.Manager
	mcpTrust        mcpTrustState // project MCP config approval; see mcp_trust.go
	logger          *config.Logger
	pushHubMemory   func(facts map[string]string) error
	hubDiscovery    func(context.Context, string) ([]tools.HubNodeInfo, error)
	hubDispatch     func(context.Context, tools.HubDispatchRequest) (tools.HubDispatchResult, error)
	repoMapBuilder  func(cwd string) (string, error) // builds repo map for codebase context

	customToolRegistry *tools.CustomToolRegistry
	machine            machine.Sampler // GET /api/system; see system_routes.go

	releaseLock func()                                 // releases the worker ownership lock
	serve       func(*http.Server, net.Listener) error // replaced in tests
}

// NewServer creates a new daemon server.
// If the preferences contain a saved auth token, it is reused so that
// mobile clients can reconnect without scanning a new QR code.
// Otherwise a fresh token is generated and saved to preferences.
func NewServer(st *store.Store, apiKey, modelID, modelLabel string, prov provider.Provider, prefs *config.Preferences) *Server {
	token := ""
	if prefs != nil {
		token = config.StoredSecret(*prefs, "daemon.auth_token")
	}
	if token == "" {
		token = generateAuthToken()
	}
	return &Server{
		store:             st,
		apiKey:            apiKey,
		modelID:           modelID,
		modelLabel:        modelLabel,
		provider:          prov,
		prefs:             prefs,
		agents:            make(map[string]*agent.Service),
		askChans:          make(map[string]sessionAsk),
		activeSubmissions: make(map[string]*activeSubmission),
		broadcasters:      NewBroadcasterManager(),
		ready:             make(chan struct{}),
		token:             token,
		localRunToken:     generateAuthToken(),
		executionEpoch:    domain.NewUUID(),
	}
}

// regenerateToken serializes authentication, persistence and adoption of the new token.
func (s *Server) regenerateToken(current string) (string, int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if current == "" || subtle.ConstantTimeCompare([]byte(current), []byte(s.token)) != 1 {
		return "", http.StatusUnauthorized, errors.New("unauthorized")
	}

	next := generateAuthToken()
	if next == "" {
		return "", http.StatusInternalServerError, errors.New("could not generate worker token")
	}
	var previous *LockfileData
	if s.port != 0 {
		lf, err := ReadLockfile()
		if err != nil || lf.PID != os.Getpid() || lf.Port != s.port {
			return "", http.StatusInternalServerError, errors.New("could not verify the worker lockfile")
		}
		updated := *lf
		updated.Token = next
		if err := writeLockfileData(updated); err != nil {
			return "", http.StatusInternalServerError, fmt.Errorf("update worker lockfile: %w", err)
		}
		previous = lf
	}
	if s.prefs != nil {
		// The token is a secret: Set saves it in the credential store and
		// leaves s.prefs unchanged when that fails.
		if err := s.prefs.Set("daemon.auth_token", next); err != nil {
			if previous != nil {
				if rollbackErr := writeLockfileData(*previous); rollbackErr != nil {
					s.errorf("daemon token rotation: restore lockfile: %v", rollbackErr)
				}
			}
			return "", http.StatusInternalServerError, fmt.Errorf("save worker token: %w", err)
		}
	}
	s.token = next
	return next, http.StatusOK, nil
}

func generateAuthToken() string {
	var b [32]byte
	if _, err := rand.Read(b[:]); err != nil {
		// Extremely unlikely; empty token means auth check will reject requests.
		return ""
	}
	return hex.EncodeToString(b[:])
}

// AuthToken returns the daemon auth token for trusted in-process callers.
func (s *Server) AuthToken() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.token
}

// SetAgentFactory sets the factory used to create new agents. Must be called
// before Start() if agents should be usable.
func (s *Server) SetAgentFactory(f AgentFactory) {
	s.newAgent = f
}

// SetHostedProvider configures inference for Hub-managed sessions on an enrolled worker.
func (s *Server) SetHostedProvider(p provider.Provider, closeExecution func(string)) {
	s.hostedProvider = p
	s.closeHosted = closeExecution
}

// SetPairedWorkspace binds an enrolled worker's sessions to its resolved workspace.
func (s *Server) SetPairedWorkspace(path string) {
	s.pairedWorkspace = path
}

// SetDetectGitRepo sets the function used to detect git repos.
func (s *Server) SetDetectGitRepo(f DetectGitRepoFunc) {
	s.detectGitRepo = f
}

// SetQuiet controls whether startup logs are suppressed.
func (s *Server) SetQuiet(quiet bool) {
	s.quiet = quiet
}

// SetLogger sets the logger for the daemon server.
func (s *Server) SetLogger(l *config.Logger) {
	s.logger = l
}

// SetPushHubMemory sets the callback for pushing shared memory facts to the hub.
func (s *Server) SetPushHubMemory(fn func(facts map[string]string) error) {
	s.pushHubMemory = fn
}

// SetHubDiscovery sets the callback that lists the workers a session's owner
// may use. The worker role sets it only when enrolled with a shared Hub; while
// it is nil, agents do not offer hub_discovery to the model.
func (s *Server) SetHubDiscovery(fn func(context.Context, string) ([]tools.HubNodeInfo, error)) {
	s.hubDiscovery = fn
}

// SetHubDispatch sets the callback that runs a prompt on another worker
// through the shared Hub. While it is nil, agents do not offer hub_dispatch.
func (s *Server) SetHubDispatch(fn func(context.Context, tools.HubDispatchRequest) (tools.HubDispatchResult, error)) {
	s.hubDispatch = fn
}

// SetRepoMapBuilder sets the callback for building repo maps for codebase context.
func (s *Server) SetRepoMapBuilder(fn func(cwd string) (string, error)) {
	s.repoMapBuilder = fn
}

// SetCustomToolRegistry sets the custom tool registry used by all agents on this server.
func (s *Server) SetCustomToolRegistry(r *tools.CustomToolRegistry) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.customToolRegistry = r
}

// logf writes a timestamped log line if a logger is configured.
func (s *Server) logf(format string, args ...any) {
	if s.logger != nil {
		s.logger.Printf(format, args...)
	}
}

// warnf logs something that went wrong but was handled; the Hub shows it
// at level warn.
func (s *Server) warnf(format string, args ...any) {
	if s.logger != nil {
		s.logger.Warnf(format, args...)
	}
}

// errorf logs a failure; the Hub shows it at level error.
func (s *Server) errorf(format string, args ...any) {
	if s.logger != nil {
		s.logger.Errorf(format, args...)
	}
}

// debugf writes a routine detail to the local log file only; the Hub's
// Logs page never sees it.
func (s *Server) debugf(format string, args ...any) {
	if s.logger != nil {
		s.logger.Debugf(format, args...)
	}
}

// SetBindAddress sets the network interface to bind to (e.g., "localhost", "0.0.0.0").
// Must be called before Start(). Defaults to "localhost" if not set.
func (s *Server) SetBindAddress(addr string) {
	s.bindAddr = addr
}

// NodeInfo returns the current capabilities of this daemon for hub registration.
func (s *Server) NodeInfo() map[string]any {
	s.mu.Lock()
	defer s.mu.Unlock()

	info := map[string]any{
		"platform": runtime.GOOS,
		"arch":     runtime.GOARCH,
	}
	if s.provider != nil {
		info["provider"] = s.provider.Name()
	}
	if s.modelLabel != "" {
		info["model"] = s.modelLabel
	}

	builtinTools := make([]string, 0, len(tools.AllTools()))
	for _, t := range tools.AllTools() {
		builtinTools = append(builtinTools, t.Spec.Name)
	}
	info["tools"] = builtinTools

	if s.mcpManager != nil {
		info["mcp_tools"] = s.mcpManager.ToolNames()
	}
	return info
}

// BindAddress returns the bind address. Returns "localhost" if not explicitly set.
func (s *Server) BindAddress() string {
	if s.bindAddr == "" {
		return "localhost"
	}
	return s.bindAddr
}

// Start begins listening on the given port. If the port is taken, falls back
// to an OS-assigned port. Blocks until the server shuts down.
func (s *Server) Start(port int) (err error) {
	release, err := claimWorkerLock()
	if err != nil {
		return err
	}
	s.releaseLock = release
	defer func() {
		if err != nil {
			s.stopStarted()
		}
	}()
	// Older executables do not take the ownership lock; respect a live one's lockfile.
	if existing, err := ReadLockfile(); err == nil && existing.PID != os.Getpid() && !IsLockfileStale(existing) {
		return fmt.Errorf("%w on port %d", errWorkerRunning, existing.Port)
	}
	bindAddr := s.bindAddr
	if bindAddr == "" {
		bindAddr = "localhost" // secure default
	}

	ln, err := net.Listen("tcp", fmt.Sprintf("%s:%d", bindAddr, port))
	if err != nil {
		// Port in use -- let OS assign
		ln, err = net.Listen("tcp", fmt.Sprintf("%s:0", bindAddr))
		if err != nil {
			return fmt.Errorf("listening: %w", err)
		}
	}
	defer ln.Close()
	s.port = ln.Addr().(*net.TCPAddr).Port
	s.debugf("server starting on %s:%d", bindAddr, s.port)
	if !s.quiet {
		fmt.Fprintf(os.Stderr, "muxd worker listening on %s:%d\n", bindAddr, s.port)
	}

	if err := writeLockfileData(LockfileData{
		PID: os.Getpid(), Port: s.port, Token: s.AuthToken(), RunToken: s.localRunToken,
		BindAddr: bindAddr, StartedAt: time.Now(),
	}); err != nil {
		return fmt.Errorf("writing lockfile: %w", err)
	}

	if err := s.store.ReconcileScheduledToolJobs(s.executionEpoch); err != nil {
		return fmt.Errorf("reconcile scheduled occurrences: %w", err)
	}

	// Initialize MCP connections in background so it doesn't block HTTP serving.
	go s.initMCP()

	s.sched = s.newToolScheduler()
	s.sched.Start()

	// No WriteTimeout: SSE streams and agent turns run for minutes.
	s.server = &http.Server{
		Handler:           s.Handler(),
		ReadHeaderTimeout: 10 * time.Second,
		IdleTimeout:       2 * time.Minute,
	}
	serve := s.serve
	if serve == nil {
		serve = (*http.Server).Serve
	}
	close(s.ready)
	if err := serve(s.server, ln); err != nil && !errors.Is(err, http.ErrServerClosed) {
		return fmt.Errorf("serving: %w", err)
	}
	return nil
}

// stopStarted undoes a Start that failed: it stops the scheduler, removes the
// lockfile this worker wrote and releases the ownership lock.
func (s *Server) stopStarted() {
	if s.sched != nil {
		s.sched.Stop()
	}
	if lf, err := ReadLockfile(); err == nil && lf.PID == os.Getpid() && lf.Port == s.port {
		if err := RemoveLockfile(); err != nil {
			s.errorf("worker: remove lockfile: %v", err)
		}
	}
	if s.releaseLock != nil {
		s.releaseLock()
	}
}

// Handler returns the authenticated worker API for an HTTP listener.
func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()
	s.registerRoutes(mux)
	return mux
}

// Shutdown gracefully stops the server and removes the lockfile.
func (s *Server) Shutdown(ctx context.Context) error {
	s.logf("server shutting down")
	s.localRuns.stop(ctx)
	s.mcpTrust.stop()
	s.mu.Lock()
	mgr := s.mcpManager
	s.mu.Unlock()
	var err error
	if mgr != nil {
		mgr.StopAll()
	}
	if s.sched != nil {
		s.sched.Stop()
	}
	tools.CloseLSP()
	if s.server != nil {
		err = s.server.Shutdown(ctx)
		if err != nil && ctx.Err() != nil {
			// Close event streams that outlived the grace period instead of
			// failing the stop.
			s.logf("closing connections still open after the shutdown grace period")
			err = s.server.Close()
		}
	}
	if err := RemoveLockfile(); err != nil {
		s.errorf("worker: remove lockfile: %v", err)
	}
	if s.releaseLock != nil {
		s.releaseLock()
	}
	return err
}

// Ready closes after the HTTP server and discovery record are initialized.
func (s *Server) Ready() <-chan struct{} { return s.ready }

// Port returns the actual listening port. Blocks until Start() has bound the
// listener and assigned the port.
func (s *Server) Port() int {
	<-s.ready
	return s.port
}
