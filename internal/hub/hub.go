// Copyright (c) 2026 muxd.sh by Bata Labs
// SPDX-License-Identifier: MIT

package hub

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	"crypto/tls"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/batalabs/muxd/internal/config"
	"github.com/batalabs/muxd/internal/store"
)

// NodeStatus represents the health state of a registered node.
type NodeStatus string

const (
	StatusOnline  NodeStatus = "online"
	StatusOffline NodeStatus = "offline"

	healthCheckInterval = 30 * time.Second
	offlineCutoff       = 90 * time.Second
	purgeCutoff         = 1 * time.Hour
)

// Node represents a registered muxd instance.
type Node struct {
	ID           string     `json:"id"`
	Name         string     `json:"name"`
	Host         string     `json:"host"`
	Port         int        `json:"port"`
	Token        string     `json:"-"` // never sent to clients
	Endpoint     string     `json:"-"` // owner-approved HTTPS origin for enrolled workers
	Version      string     `json:"version"`
	Status       NodeStatus `json:"status"`
	RegisteredAt time.Time  `json:"registered_at"`
	LastSeenAt   time.Time  `json:"last_seen_at"`

	// Capabilities reported by the node at registration and heartbeat.
	Platform   string   `json:"platform,omitempty"`
	Arch       string   `json:"arch,omitempty"`
	Provider   string   `json:"provider,omitempty"`
	Model      string   `json:"model,omitempty"`
	Tools      []string `json:"tools,omitempty"`
	MCPTools   []string `json:"mcp_tools,omitempty"`
	InstanceID string   `json:"instance_id,omitempty"`
	Workspace  string   `json:"workspace,omitempty"`
	Engines    []string `json:"engines,omitempty"`
}

// Hub is the central coordinator that tracks nodes, proxies requests,
// aggregates sessions, streams logs, and routes messages between workers
// and communication channels (Slack, email, SMS).
type Hub struct {
	db              *sql.DB
	store           *store.Store // main store for worker data
	token           string
	prefs           *config.Preferences
	mu              sync.RWMutex
	prefsMu         sync.Mutex // guards prefs, which the settings API and page both write
	nodes           map[string]*Node
	version         string
	logBroker       *logBroker
	server          *http.Server
	port            int
	bindAddr        string
	ready           chan struct{}
	done            chan struct{}
	local           bool // built-in Hub on 127.0.0.1 with a private credential
	dashboardTicket dashboardTicket
	accounts        *hubAccounts
	network         Network
	localWorkerID   string             // the worker this Hub runs in its own process
	localServer     *localWorkerServer // loopback listener for that worker
	toWorkers       *http.Transport
	workerOpsMu     sync.Mutex
	dispatches      dispatchLimiter
	stopLocal       func()
	plainPages      bool // serve the server-rendered Access pages even with the React bundle (tests)

	reloadMu    sync.Mutex
	reloadModel func(config.Preferences) error
	logger      *config.Logger
	router      *ChannelRouter

	agentSecrets    agentSecretStore                 // nil uses the muxd credential store
	newAgentChannel func(SlackChannelConfig) Channel // nil connects to Slack
}

// NewHub creates a Hub. localToken is the private credential of the built-in
// local Hub; when it is empty a random one is generated. The token is never
// stored: the local Hub hands it to its own worker and writes it to its
// lockfile for the CLI on this computer. Account-mode Hubs never accept it.
func NewHub(db *sql.DB, prefs *config.Preferences, logger *config.Logger, localToken string) *Hub {
	token := localToken
	if token == "" {
		token = generateHubToken()
	}
	// Earlier releases stored a shared Hub token here; it no longer grants access.
	if _, err := db.Exec(`DELETE FROM settings WHERE key = 'hub_auth_token'`); err != nil && logger != nil {
		logger.Printf("removing the old shared Hub token: %v", err)
	}

	h := &Hub{
		db:        db,
		token:     token,
		prefs:     prefs,
		nodes:     make(map[string]*Node),
		logBroker: newLogBroker(),
		ready:     make(chan struct{}),
		done:      make(chan struct{}),
		logger:    logger,
	}
	h.router = NewChannelRouter(h)
	// Load existing nodes from the database into memory.
	h.loadNodes()

	// Wire up channels from config.
	h.setupChannels()

	return h
}

// AuthToken returns the built-in local Hub's private credential.
func (h *Hub) AuthToken() string { return h.token }

// Ready closes after the HTTP server and discovery record are initialized.
func (h *Hub) Ready() <-chan struct{} { return h.ready }

// Port returns the port the hub is listening on. Blocks until Start() has bound.
func (h *Hub) Port() int {
	<-h.ready
	return h.port
}

// SetVersion sets the version string reported by the health endpoint.
func (h *Hub) SetVersion(v string) { h.version = v }

// SetBindAddress sets the network interface to bind to.
func (h *Hub) SetBindAddress(addr string) { h.bindAddr = addr }

// SetLocalMode makes this the built-in local Hub. It binds to 127.0.0.1 and
// accepts its private local credential for the worker API, the CLI's stop
// command and dashboard tickets.
func (h *Hub) SetLocalMode() {
	h.local = true
	h.bindAddr = "127.0.0.1"
}

// SetLocalStop connects the authenticated local stop command to the runtime.
func (h *Hub) SetLocalStop(stop func()) { h.stopLocal = stop }

// SetLocalModelReloader registers how the built-in worker applies a model
// made the default on the Models page. Pass nil when the worker stops.
func (h *Hub) SetLocalModelReloader(reload func(config.Preferences) error) {
	h.reloadMu.Lock()
	defer h.reloadMu.Unlock()
	h.reloadModel = reload
}

// applyLocalModel hands saved preferences to the running built-in worker. It
// reports false when there is no worker or it could not switch, so the page
// can ask for a restart instead.
func (h *Hub) applyLocalModel(prefs config.Preferences) bool {
	h.reloadMu.Lock()
	reload := h.reloadModel
	h.reloadMu.Unlock()
	if reload == nil {
		return false
	}
	if err := reload(prefs); err != nil {
		fmt.Fprintf(os.Stderr, "applying the new model: %v\n", err)
		return false
	}
	return true
}

// SetStore sets the main store for worker data.
func (h *Hub) SetStore(s *store.Store) { h.store = s }

// Start begins serving the hub HTTP API on the given port.
func (h *Hub) Start(port int) error {
	bindAddr := h.bindAddr
	mode := h.networkMode()
	if h.accounts != nil && !mode.Direct() && bindAddr != "127.0.0.1" {
		return fmt.Errorf("account-mode Hub must bind to 127.0.0.1 behind its HTTPS proxy")
	}
	if h.accounts == nil && (!h.local || bindAddr != "127.0.0.1") {
		return errors.New("a Hub without sign-in runs only as the built-in local Hub on 127.0.0.1")
	}
	if h.accounts != nil && mode.ServesTLS() && h.network.Certs == nil {
		return errors.New("an HTTPS Hub needs a certificate")
	}

	ln, err := net.Listen("tcp", net.JoinHostPort(bindAddr, strconv.Itoa(port)))
	if err != nil {
		if h.accounts != nil {
			return fmt.Errorf("binding account-mode Hub: %w", err)
		}
		ln, err = net.Listen("tcp", net.JoinHostPort(bindAddr, "0"))
		if err != nil {
			return fmt.Errorf("listening: %w", err)
		}
	}
	h.port = ln.Addr().(*net.TCPAddr).Port
	h.debugf("hub starting on %s:%d", bindAddr, h.port)
	scheme := "http"
	if h.accounts != nil && mode.ServesTLS() {
		scheme = "https"
		ln = tls.NewListener(ln, h.network.Certs.TLSConfig())
	}
	if h.accounts == nil {
		// The shared Hub prints a full summary once it is ready.
		fmt.Fprintf(os.Stderr, "muxd hub listening on %s://%s\n", scheme, net.JoinHostPort(bindAddr, strconv.Itoa(h.port)))
	}
	localCredential := h.token
	if h.accounts != nil {
		localCredential = ""
	}
	if err := writeHubLockfile(h.port, localCredential, bindAddr, h.stopLocal != nil); err != nil {
		_ = ln.Close()
		return fmt.Errorf("writing hub lockfile: %w", err)
	}

	go h.startHealthChecker()

	// Agents' Slack tokens move out of the agent database before any
	// channel reads them. The router also runs with no channels, so an agent
	// given tokens later starts answering without a restart.
	h.migrateAgentSecrets()
	h.loadAgentChannels()
	h.router.Start(context.Background())

	mux := http.NewServeMux()
	h.registerRoutes(mux)
	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		start := time.Now()
		rec := &statusRecorder{ResponseWriter: w, status: http.StatusOK}
		defer func() {
			if err := recover(); err != nil {
				rec.status = 500
				line := fmt.Sprintf("PANIC %s %s %v", r.Method, loggedPath(r.URL.Path), err)
				h.logf("%s", line)
				fmt.Fprintln(os.Stderr, line)
				http.Error(w, "internal server error", http.StatusInternalServerError)
			}
		}()
		mux.ServeHTTP(rec, r)
		if r.URL.Path != "/api/health" { // skip health checks
			line := fmt.Sprintf("%s %s %d %s", r.Method, loggedPath(r.URL.Path), rec.status, time.Since(start).Round(time.Millisecond))
			h.logf("%s", line)
			fmt.Fprintln(os.Stderr, line)
		}
	})
	h.server = newHubServer(handler)
	close(h.ready)
	if err := h.server.Serve(ln); err != nil && !errors.Is(err, http.ErrServerClosed) {
		return fmt.Errorf("serving hub: %w", err)
	}
	return nil
}

// hubReadHeaderTimeout bounds how long a client may take to send request
// headers. There is no write timeout because log and session streams stay open.
const hubReadHeaderTimeout = 10 * time.Second

func newHubServer(handler http.Handler) *http.Server {
	return &http.Server{Handler: handler, ReadHeaderTimeout: hubReadHeaderTimeout}
}

// Shutdown gracefully stops the hub server.
func (h *Hub) Shutdown(ctx context.Context) error {
	h.logf("hub shutting down")
	close(h.done)
	if h.router != nil {
		h.router.Stop()
	}
	var err error
	if h.server != nil {
		err = shutdownServer(ctx, h.server, h.logf)
	}
	if h.localServer != nil {
		err = errors.Join(err, shutdownServer(ctx, h.localServer.server, h.logf))
	}
	if rmErr := removeHubLockfile(); rmErr != nil {
		h.logf("removing hub lockfile: %v", rmErr)
	}
	return err
}

// ---------------------------------------------------------------------------
// Channel setup
// ---------------------------------------------------------------------------

// setupChannels reads channel config from the hub database and registers
// channels with the router. Channel configs are stored as JSON in the
// hub settings table.
func (h *Hub) setupChannels() {
	// Check for Slack config in settings or environment
	slackConfig := h.loadSlackConfig()
	if slackConfig != nil {
		ch := NewSlackChannel(*slackConfig)
		h.router.AddChannel(ch)
		h.logf("slack channel configured")
	}
}

// loadSlackConfig reads Slack config from preferences (config.json).
func (h *Hub) loadSlackConfig() *SlackChannelConfig {
	if h.prefs == nil {
		return nil
	}

	h.prefsMu.Lock()
	botToken := h.prefs.SlackBotToken
	appToken := h.prefs.SlackAppToken
	h.prefsMu.Unlock()

	// Fall back to environment variables
	if botToken == "" {
		botToken = os.Getenv("SLACK_BOT_TOKEN")
	}
	if appToken == "" {
		appToken = os.Getenv("SLACK_APP_TOKEN")
	}

	if botToken == "" || appToken == "" {
		return nil
	}

	return &SlackChannelConfig{
		BotToken: botToken,
		AppToken: appToken,
	}
}

// ---------------------------------------------------------------------------
// Auth middleware
// ---------------------------------------------------------------------------

// withAuth guards the built-in local Hub's API with its private credential,
// sent as a bearer token. Account-mode Hubs never serve this API.
func (h *Hub) withAuth(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if h.accounts != nil || !h.local {
			writeHubJSON(w, http.StatusUnauthorized, map[string]string{"error": "unauthorized"})
			return
		}
		got, _ := strings.CutPrefix(strings.TrimSpace(r.Header.Get("Authorization")), "Bearer ")
		got = strings.TrimSpace(got)
		if got == "" || h.token == "" || subtle.ConstantTimeCompare([]byte(got), []byte(h.token)) != 1 {
			writeHubJSON(w, http.StatusUnauthorized, map[string]string{"error": "unauthorized"})
			return
		}
		next(w, r)
	}
}

// ---------------------------------------------------------------------------
// Helpers
// ---------------------------------------------------------------------------

// debugf writes a routine detail to the local log file only.
func (h *Hub) debugf(format string, args ...any) {
	if h.logger != nil {
		h.logger.Debugf(format, args...)
	}
}

func (h *Hub) logf(format string, args ...any) {
	if h.logger != nil {
		h.logger.Printf(format, args...)
	}
}

// statusRecorder wraps http.ResponseWriter to capture the status code.
type statusRecorder struct {
	http.ResponseWriter
	status int
}

func (r *statusRecorder) WriteHeader(code int) {
	r.status = code
	r.ResponseWriter.WriteHeader(code)
}

// Flush passes through to the underlying ResponseWriter if it supports flushing.
func (r *statusRecorder) Flush() {
	if f, ok := r.ResponseWriter.(http.Flusher); ok {
		f.Flush()
	}
}

func generateHubToken() string {
	var b [32]byte
	if _, err := rand.Read(b[:]); err != nil {
		return ""
	}
	return hex.EncodeToString(b[:])
}

// Request body caps for the local Hub's JSON API.
const (
	maxHubJSONBody  = 64 << 10
	maxHubBulkJSON  = 1 << 20
	msgBodyTooLarge = "request body too large"
	msgInvalidJSON  = "invalid json"
)

// decodeHubJSON decodes a JSON request body of at most limit bytes. On failure
// it writes the response itself: 413 for an oversized body, 400 otherwise.
func decodeHubJSON(w http.ResponseWriter, r *http.Request, limit int64, v any) bool {
	err := json.NewDecoder(http.MaxBytesReader(w, r.Body, limit)).Decode(v)
	if err == nil {
		return true
	}
	var tooLarge *http.MaxBytesError
	if errors.As(err, &tooLarge) {
		writeHubJSON(w, http.StatusRequestEntityTooLarge, map[string]string{"error": msgBodyTooLarge})
		return false
	}
	writeHubJSON(w, http.StatusBadRequest, map[string]string{"error": msgInvalidJSON})
	return false
}

func writeHubJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	if err := json.NewEncoder(w).Encode(v); err != nil {
		fmt.Fprintf(os.Stderr, "hub: write json: %v\n", err)
	}
}

// shutdownServer stops srv gracefully until ctx ends, then closes whatever
// is still open, such as a terminal's event stream, so a stop or restart
// never hangs or fails just because a client kept a connection.
func shutdownServer(ctx context.Context, srv *http.Server, logf func(string, ...any)) error {
	err := srv.Shutdown(ctx)
	if err == nil || ctx.Err() == nil {
		return err
	}
	logf("closing connections still open after the shutdown grace period")
	return srv.Close()
}
