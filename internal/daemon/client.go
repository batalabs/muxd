// Copyright (c) 2026 muxd.sh by Bata Labs
// SPDX-License-Identifier: MIT

package daemon

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/batalabs/muxd/internal/hubtrust"
	"github.com/batalabs/muxd/internal/sse"
)

// SSEEvent is a type alias for sse.Event for backward compatibility.
type SSEEvent = sse.Event

// ParseSSEStream is an alias for sse.ParseStream for backward compatibility.
var ParseSSEStream = sse.ParseStream

// ParseSSEEvent is an alias for sse.ParseEvent for backward compatibility.
var ParseSSEEvent = sse.ParseEvent

const (
	clientTimeout      = 10 * time.Second
	healthCheckTimeout = 2 * time.Second
	pollInterval       = 50 * time.Millisecond
)

// DaemonClient is the HTTP client used by the TUI to communicate with the daemon server.
type DaemonClient struct {
	baseURL    string
	httpClient *http.Client
	authMu     sync.RWMutex
	authToken  string
	// busyWaitOverride shortens how long Submit waits for a busy session (tests).
	busyWaitOverride time.Duration
}

// NewDaemonClient creates a new client for the daemon at the given port.
func NewDaemonClient(port int) *DaemonClient {
	return &DaemonClient{
		baseURL:    fmt.Sprintf("http://localhost:%d", port),
		httpClient: &http.Client{Timeout: clientTimeout},
	}
}

// RestrictRedirects keeps account credentials bound to their configured Hub:
// redirects are not followed, and an HTTPS Hub is trusted through the
// system's roots plus the certificate pinned for it (see hubtrust). Call it
// after SetBaseURL.
func (c *DaemonClient) RestrictRedirects() {
	c.httpClient.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	if u, err := url.Parse(c.baseURL); err == nil && u.Scheme == "https" {
		c.httpClient.Transport = hubtrust.Transport(u.Scheme + "://" + u.Host)
	}
}

// SetAuthToken sets the daemon bearer token used on protected endpoints.
func (c *DaemonClient) SetAuthToken(token string) {
	c.authMu.Lock()
	defer c.authMu.Unlock()
	c.authToken = strings.TrimSpace(token)
}

// AuthToken returns the current auth token.
func (c *DaemonClient) AuthToken() string {
	c.authMu.RLock()
	defer c.authMu.RUnlock()
	return c.authToken
}

// Port returns the daemon port by parsing the baseURL.
func (c *DaemonClient) Port() int {
	// baseURL format: "http://localhost:4096"
	parts := strings.Split(c.baseURL, ":")
	if len(parts) >= 3 {
		port, err := strconv.Atoi(parts[2])
		if err == nil {
			return port
		}
	}
	return 0
}

func (c *DaemonClient) do(req *http.Request) (*http.Response, error) {
	if token := c.AuthToken(); token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	return c.httpClient.Do(req)
}

// HealthInfo contains information returned by the daemon health endpoint.
type HealthInfo struct {
	Port     int
	PID      int
	Model    string
	Provider string
	Mode     string // "hub" when connected to a hub, empty for direct daemon
}

// Health checks if the daemon is responding.
func (c *DaemonClient) Health() error {
	_, err := c.HealthCheck()
	return err
}

// HealthCheck returns detailed health info from the daemon.
func (c *DaemonClient) HealthCheck() (*HealthInfo, error) {
	client := &http.Client{Timeout: healthCheckTimeout, CheckRedirect: c.httpClient.CheckRedirect, Transport: c.httpClient.Transport}
	req, err := http.NewRequest(http.MethodGet, c.baseURL+"/api/health", nil)
	if err != nil {
		return nil, fmt.Errorf("health check: %w", err)
	}
	if token := c.AuthToken(); token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	resp, err := client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("health check: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("health check: status %d", resp.StatusCode)
	}
	var raw map[string]any
	if err := json.NewDecoder(resp.Body).Decode(&raw); err != nil {
		return nil, fmt.Errorf("health check: decode: %w", err)
	}
	info := &HealthInfo{}
	if v, ok := raw["port"].(float64); ok {
		info.Port = int(v)
	}
	if v, ok := raw["pid"].(float64); ok {
		info.PID = int(v)
	}
	if v, ok := raw["model"].(string); ok {
		info.Model = v
	}
	if v, ok := raw["provider"].(string); ok {
		info.Provider = v
	}
	if v, ok := raw["mode"].(string); ok {
		info.Mode = v
	}
	return info, nil
}

// WaitReady polls Health() until the daemon is responsive or the timeout is reached.
func (c *DaemonClient) WaitReady(timeout time.Duration) error {
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		if err := c.Health(); err == nil {
			return nil
		}
		time.Sleep(pollInterval)
	}
	return fmt.Errorf("worker not ready after %v", timeout)
}

// SetBaseURL overrides the base URL (useful for testing or remote connections).
func (c *DaemonClient) SetBaseURL(url string) {
	c.baseURL = url
}

// BaseURL returns the current base URL.
func (c *DaemonClient) BaseURL() string {
	return c.baseURL
}
