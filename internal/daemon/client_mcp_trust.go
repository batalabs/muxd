// Copyright (c) 2026 muxd.sh by Bata Labs
// SPDX-License-Identifier: MIT

package daemon

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
)

// ErrMCPTrustStale reports that the project MCP config changed after it was
// reviewed, so the decision was not recorded.
var ErrMCPTrustStale = errors.New("the project MCP config changed since it was reviewed")

// GetMCPTrust returns the worker's project MCP config and whether it waits
// for approval.
func (c *DaemonClient) GetMCPTrust() (*MCPTrustSummary, error) {
	req, err := http.NewRequest(http.MethodGet, c.baseURL+"/api/mcp/trust", nil)
	if err != nil {
		return nil, fmt.Errorf("creating request: %w", err)
	}
	resp, err := c.do(req)
	if err != nil {
		return nil, fmt.Errorf("getting MCP trust: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("getting MCP trust: %w", responseError(resp))
	}
	var out MCPTrustSummary
	if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
		return nil, fmt.Errorf("parsing MCP trust: %w", err)
	}
	return &out, nil
}

// DecideMCPTrust records "allow" or "deny" for the project MCP config with
// the given hash. Allow starts its servers on the worker. It returns
// ErrMCPTrustStale when the file changed since hash was read.
func (c *DaemonClient) DecideMCPTrust(hash, decision string) error {
	body, err := json.Marshal(MCPTrustDecision{Hash: hash, Decision: decision})
	if err != nil {
		return fmt.Errorf("encoding MCP trust decision: %w", err)
	}
	req, err := http.NewRequest(http.MethodPost, c.baseURL+"/api/mcp/trust", bytes.NewReader(body))
	if err != nil {
		return fmt.Errorf("creating request: %w", err)
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := c.do(req)
	if err != nil {
		return fmt.Errorf("sending MCP trust decision: %w", err)
	}
	defer resp.Body.Close()
	switch resp.StatusCode {
	case http.StatusOK:
		return nil
	case http.StatusConflict:
		return ErrMCPTrustStale
	}
	return fmt.Errorf("sending MCP trust decision: %w", responseError(resp))
}

// responseError turns a failed worker response into an error, using the
// JSON "error" field when there is one.
func responseError(resp *http.Response) error {
	data, _ := io.ReadAll(io.LimitReader(resp.Body, 4<<10))
	var body struct {
		Error string `json:"error"`
	}
	if json.Unmarshal(data, &body) == nil && body.Error != "" {
		return fmt.Errorf("HTTP %d: %s", resp.StatusCode, body.Error)
	}
	if msg := strings.TrimSpace(string(data)); msg != "" && len(msg) < 200 {
		return fmt.Errorf("HTTP %d: %s", resp.StatusCode, msg)
	}
	return fmt.Errorf("HTTP %d", resp.StatusCode)
}
