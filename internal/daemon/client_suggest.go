// Copyright (c) 2026 muxd.sh by Bata Labs
// SPDX-License-Identifier: MIT

package daemon

import (
	"encoding/json"
	"fmt"
	"net/http"
	"time"
)

// suggestClientTimeout covers the worker's own 8s side-request limit.
const suggestClientTimeout = 12 * time.Second

// SuggestFollowUp asks the worker for one suggested next prompt. An empty
// string means there is no suggestion.
func (c *DaemonClient) SuggestFollowUp(sessionID string) (string, error) {
	req, err := http.NewRequest(http.MethodPost, c.baseURL+"/api/sessions/"+sessionID+"/suggest", nil)
	if err != nil {
		return "", fmt.Errorf("creating request: %w", err)
	}
	if token := c.AuthToken(); token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	client := &http.Client{Timeout: suggestClientTimeout, CheckRedirect: c.httpClient.CheckRedirect, Transport: c.httpClient.Transport}
	resp, err := client.Do(req)
	if err != nil {
		return "", fmt.Errorf("suggest: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("suggest: HTTP %d", resp.StatusCode)
	}
	var out struct {
		Suggestion string `json:"suggestion"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
		return "", fmt.Errorf("suggest: decoding response: %w", err)
	}
	return out.Suggestion, nil
}
