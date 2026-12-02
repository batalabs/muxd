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

	"github.com/batalabs/muxd/internal/domain"
)

// CreateSession creates a new session on the daemon.
func (c *DaemonClient) CreateSession(projectPath, modelID string) (string, error) {
	body, _ := json.Marshal(map[string]string{
		"project_path": projectPath,
		"model_id":     modelID,
	})
	req, err := http.NewRequest(http.MethodPost, c.baseURL+"/api/sessions", bytes.NewReader(body))
	if err != nil {
		return "", fmt.Errorf("creating request: %w", err)
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := c.do(req)
	if err != nil {
		return "", fmt.Errorf("creating session: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		raw, _ := io.ReadAll(resp.Body)
		if strings.TrimSpace(string(raw)) == "" {
			return "", fmt.Errorf("creating session: HTTP %d", resp.StatusCode)
		}
		return "", fmt.Errorf("creating session: HTTP %d: %s", resp.StatusCode, strings.TrimSpace(string(raw)))
	}

	var result struct {
		SessionID string `json:"session_id"`
		Error     string `json:"error"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&result); err != nil {
		return "", fmt.Errorf("parsing response: %w", err)
	}
	if result.Error != "" {
		return "", fmt.Errorf("creating session: %s", result.Error)
	}
	return result.SessionID, nil
}

// GetSession retrieves session metadata.
func (c *DaemonClient) GetSession(sessionID string) (*domain.Session, error) {
	req, err := http.NewRequest(http.MethodGet, c.baseURL+"/api/sessions/"+sessionID, nil)
	if err != nil {
		return nil, fmt.Errorf("creating request: %w", err)
	}
	resp, err := c.do(req)
	if err != nil {
		return nil, fmt.Errorf("getting session: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode == http.StatusNotFound {
		return nil, fmt.Errorf("session not found: %s", sessionID)
	}

	var sess domain.Session
	if err := json.NewDecoder(resp.Body).Decode(&sess); err != nil {
		return nil, fmt.Errorf("parsing session: %w", err)
	}
	return &sess, nil
}

// BackgroundJobStatus describes a running background shell job on the daemon.
type BackgroundJobStatus struct {
	ID      string `json:"id"`
	Command string `json:"command"`
	Running bool   `json:"running"`
}

// SessionStatus is returned by GET /api/sessions/{id}/status.
type SessionStatus struct {
	SessionID      string                `json:"session_id"`
	AgentRunning   bool                  `json:"agent_running"`
	BackgroundJobs []BackgroundJobStatus `json:"background_jobs"`
	// MCPTrustPending reports that the worker's project MCP config waits
	// for approval on the worker.
	MCPTrustPending bool `json:"mcp_trust_pending"`
}

// GetSessionStatus returns agent and background-job state for a session.
func (c *DaemonClient) GetSessionStatus(sessionID string) (*SessionStatus, error) {
	req, err := http.NewRequest("GET", c.baseURL+"/api/sessions/"+sessionID+"/status", nil)
	if err != nil {
		return nil, err
	}
	resp, err := c.do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("session status: HTTP %d", resp.StatusCode)
	}
	var st SessionStatus
	if err := json.NewDecoder(resp.Body).Decode(&st); err != nil {
		return nil, err
	}
	return &st, nil
}

// IsAgentRunning checks whether the agent for the given session is currently executing.
func (c *DaemonClient) IsAgentRunning(sessionID string) bool {
	st, err := c.GetSessionStatus(sessionID)
	if err != nil {
		return false
	}
	return st.AgentRunning
}

// ListSessions lists sessions for the given project path.
func (c *DaemonClient) ListSessions(projectPath string, limit int) ([]domain.Session, error) {
	url := fmt.Sprintf("%s/api/sessions?project=%s&limit=%d", c.baseURL, projectPath, limit)
	req, err := http.NewRequest(http.MethodGet, url, nil)
	if err != nil {
		return nil, fmt.Errorf("creating request: %w", err)
	}
	resp, err := c.do(req)
	if err != nil {
		return nil, fmt.Errorf("listing sessions: %w", err)
	}
	defer resp.Body.Close()

	var sessions []domain.Session
	if err := json.NewDecoder(resp.Body).Decode(&sessions); err != nil {
		return nil, fmt.Errorf("parsing sessions: %w", err)
	}
	return sessions, nil
}

// GetMessages retrieves the message history for a session.
func (c *DaemonClient) GetMessages(sessionID string) ([]domain.TranscriptMessage, error) {
	req, err := http.NewRequest(http.MethodGet, c.baseURL+"/api/sessions/"+sessionID+"/messages", nil)
	if err != nil {
		return nil, fmt.Errorf("creating request: %w", err)
	}
	resp, err := c.do(req)
	if err != nil {
		return nil, fmt.Errorf("getting messages: %w", err)
	}
	defer resp.Body.Close()

	var msgs []domain.TranscriptMessage
	if err := json.NewDecoder(resp.Body).Decode(&msgs); err != nil {
		return nil, fmt.Errorf("parsing messages: %w", err)
	}
	return msgs, nil
}

// RenameSession sets the session title via the daemon, which also marks the
// agent as user-renamed to prevent auto-title from overwriting it.
func (c *DaemonClient) RenameSession(sessionID, title string) error {
	body, _ := json.Marshal(map[string]string{"title": title})
	req, err := http.NewRequest(http.MethodPost, c.baseURL+"/api/sessions/"+sessionID+"/title", bytes.NewReader(body))
	if err != nil {
		return fmt.Errorf("creating request: %w", err)
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := c.do(req)
	if err != nil {
		return fmt.Errorf("renaming session: %w", err)
	}
	resp.Body.Close()
	return nil
}

// BranchSession creates a new session forked from the given session.
func (c *DaemonClient) BranchSession(sessionID string, atSequence int) (*domain.Session, error) {
	body, _ := json.Marshal(map[string]int{"at_sequence": atSequence})
	req, err := http.NewRequest(http.MethodPost, c.baseURL+"/api/sessions/"+sessionID+"/branch", bytes.NewReader(body))
	if err != nil {
		return nil, fmt.Errorf("creating request: %w", err)
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := c.do(req)
	if err != nil {
		return nil, fmt.Errorf("branching session: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		var errResp struct {
			Error string `json:"error"`
		}
		_ = json.NewDecoder(resp.Body).Decode(&errResp)
		return nil, fmt.Errorf("branching session: %s", errResp.Error)
	}

	var sess domain.Session
	if err := json.NewDecoder(resp.Body).Decode(&sess); err != nil {
		return nil, fmt.Errorf("parsing branch response: %w", err)
	}
	return &sess, nil
}

// DeleteSession deletes a session by ID.
func (c *DaemonClient) DeleteSession(sessionID string) error {
	req, err := http.NewRequest(http.MethodDelete, c.baseURL+"/api/sessions/"+sessionID, nil)
	if err != nil {
		return fmt.Errorf("creating request: %w", err)
	}
	resp, err := c.do(req)
	if err != nil {
		return fmt.Errorf("deleting session: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK && resp.StatusCode != http.StatusNoContent {
		return fmt.Errorf("deleting session: status %d", resp.StatusCode)
	}
	return nil
}

// UpdateSessionTitle sets the title for a session.
func (c *DaemonClient) UpdateSessionTitle(sessionID, title string) error {
	body, _ := json.Marshal(map[string]string{"title": title})
	req, err := http.NewRequest(http.MethodPost, c.baseURL+"/api/sessions/"+sessionID+"/title", bytes.NewReader(body))
	if err != nil {
		return fmt.Errorf("creating request: %w", err)
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := c.do(req)
	if err != nil {
		return fmt.Errorf("updating session title: %w", err)
	}
	defer resp.Body.Close()
	return nil
}

// SetModel changes the model for a session.
func (c *DaemonClient) SetModel(sessionID, label, modelID string) error {
	body, _ := json.Marshal(map[string]string{
		"label":    label,
		"model_id": modelID,
	})
	req, err := http.NewRequest(http.MethodPost, c.baseURL+"/api/sessions/"+sessionID+"/model", bytes.NewReader(body))
	if err != nil {
		return fmt.Errorf("creating request: %w", err)
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := c.do(req)
	if err != nil {
		return fmt.Errorf("setting model: %w", err)
	}
	resp.Body.Close()
	return nil
}

// SetSessionPermissionMode sets a session-only permission override on the
// worker ("accept-edits"), or clears it with "". The saved mode is unchanged.
// Older workers and Hubs that do not know the route answer 404.
func (c *DaemonClient) SetSessionPermissionMode(sessionID, mode string) error {
	body, _ := json.Marshal(map[string]string{"mode": mode})
	req, err := http.NewRequest(http.MethodPost, c.baseURL+"/api/sessions/"+sessionID+"/permissions", bytes.NewReader(body))
	if err != nil {
		return fmt.Errorf("creating request: %w", err)
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := c.do(req)
	if err != nil {
		return fmt.Errorf("setting session permissions: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		raw, _ := io.ReadAll(io.LimitReader(resp.Body, 4<<10))
		if msg := strings.TrimSpace(string(raw)); msg != "" {
			return fmt.Errorf("setting session permissions: HTTP %d: %s", resp.StatusCode, msg)
		}
		return fmt.Errorf("setting session permissions: HTTP %d", resp.StatusCode)
	}
	return nil
}
