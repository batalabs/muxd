// Copyright (c) 2026 muxd.sh by Bata Labs
// SPDX-License-Identifier: MIT

package daemon

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"

	"github.com/batalabs/muxd/internal/config"
)

// GetConfig retrieves the current preferences from the daemon.
func (c *DaemonClient) GetConfig() (*config.Preferences, error) {
	req, err := http.NewRequest(http.MethodGet, c.baseURL+"/api/config", nil)
	if err != nil {
		return nil, fmt.Errorf("creating request: %w", err)
	}
	resp, err := c.do(req)
	if err != nil {
		return nil, fmt.Errorf("getting config: %w", err)
	}
	defer resp.Body.Close()

	var prefs config.Preferences
	if err := json.NewDecoder(resp.Body).Decode(&prefs); err != nil {
		return nil, fmt.Errorf("parsing config: %w", err)
	}
	return &prefs, nil
}

// SetConfig updates a preference key on the daemon.
func (c *DaemonClient) SetConfig(key, value string) (string, error) {
	body, _ := json.Marshal(map[string]string{
		"key":   key,
		"value": value,
	})
	req, err := http.NewRequest(http.MethodPost, c.baseURL+"/api/config", bytes.NewReader(body))
	if err != nil {
		return "", fmt.Errorf("creating request: %w", err)
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := c.do(req)
	if err != nil {
		return "", fmt.Errorf("setting config: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		raw, _ := io.ReadAll(resp.Body)
		if strings.TrimSpace(string(raw)) == "" {
			return "", fmt.Errorf("setting config: HTTP %d", resp.StatusCode)
		}
		return "", fmt.Errorf("setting config: HTTP %d: %s", resp.StatusCode, strings.TrimSpace(string(raw)))
	}

	var result struct {
		Status  string `json:"status"`
		Message string `json:"message"`
		Error   string `json:"error"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&result); err != nil {
		return "", fmt.Errorf("parsing response: %w", err)
	}
	if result.Error != "" {
		return "", fmt.Errorf("%s", result.Error)
	}
	return result.Message, nil
}

// MCPToolsResponse holds the response from the /api/mcp/tools endpoint.
type MCPToolsResponse struct {
	Tools    []string          `json:"tools"`
	Statuses map[string]string `json:"statuses"`
}

// GetMCPTools retrieves the list of MCP tool names and server statuses.
func (c *DaemonClient) GetMCPTools() (*MCPToolsResponse, error) {
	req, err := http.NewRequest(http.MethodGet, c.baseURL+"/api/mcp/tools", nil)
	if err != nil {
		return nil, fmt.Errorf("creating request: %w", err)
	}
	resp, err := c.do(req)
	if err != nil {
		return nil, fmt.Errorf("getting MCP tools: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("getting MCP tools: HTTP %d", resp.StatusCode)
	}

	var result MCPToolsResponse
	if err := json.NewDecoder(resp.Body).Decode(&result); err != nil {
		return nil, fmt.Errorf("parsing MCP tools: %w", err)
	}
	return &result, nil
}

// ReloadModel asks the worker to apply the model saved in its preferences to
// itself and its open sessions, as the built-in Hub's Models page does.
func (c *DaemonClient) ReloadModel() error {
	req, err := http.NewRequest(http.MethodPost, c.baseURL+"/api/model/reload", nil)
	if err != nil {
		return fmt.Errorf("creating request: %w", err)
	}
	resp, err := c.do(req)
	if err != nil {
		return fmt.Errorf("switching model: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		var result struct {
			Error string `json:"error"`
		}
		if json.NewDecoder(resp.Body).Decode(&result) == nil && result.Error != "" {
			return fmt.Errorf("switching model: %s", result.Error)
		}
		return fmt.Errorf("switching model: HTTP %d", resp.StatusCode)
	}
	return nil
}
