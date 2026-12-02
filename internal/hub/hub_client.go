// Copyright (c) 2026 muxd.sh by Bata Labs
// SPDX-License-Identifier: MIT

package hub

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"time"

	"github.com/batalabs/muxd/internal/hubtrust"
)

const hubClientTimeout = 10 * time.Second

// HubClient is used by the TUI to communicate with a hub for node listing.
// Once a node is selected, all session/agent traffic goes through the existing
// DaemonClient with a proxy-prefixed baseURL.
type HubClient struct {
	baseURL   string
	authToken string
	client    *http.Client
	listPath  string
}

// NewHubClient creates a client for TUI-to-hub communication.
func NewHubClient(baseURL, token string) *HubClient {
	return &HubClient{
		baseURL:   baseURL,
		authToken: token,
		client:    &http.Client{Timeout: hubClientTimeout},
		listPath:  "/api/hub/nodes",
	}
}

// NewAccountHubClient provides an account-filtered worker list.
func NewAccountHubClient(baseURL, credential string) *HubClient {
	client := NewHubClient(baseURL, credential)
	client.listPath = "/api/account/nodes"
	client.client.CheckRedirect = noHubRedirect
	// Trust the system's roots plus the certificate pinned for this Hub.
	client.client.Transport = hubtrust.Transport(baseURL)
	return client
}

// ListNodes retrieves the list of registered nodes from the hub.
func (c *HubClient) ListNodes() ([]*Node, error) {
	var nodes []*Node
	if err := c.getList(c.listPath, &nodes); err != nil {
		return nil, fmt.Errorf("listing workers: %w", err)
	}
	return nodes, nil
}

func (c *HubClient) ListAccountModels(workerID string) ([]AccountModel, error) {
	var models []AccountModel
	if err := c.getList("/api/account/nodes/"+url.PathEscape(workerID)+"/models", &models); err != nil {
		return nil, fmt.Errorf("listing models: %w", err)
	}
	return models, nil
}

func (c *HubClient) getList(path string, destination any) error {
	req, err := http.NewRequest(http.MethodGet, c.baseURL+path, nil)
	if err != nil {
		return err
	}
	if c.authToken != "" {
		req.Header.Set("Authorization", "Bearer "+c.authToken)
	}

	resp, err := c.client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		if resp.StatusCode == http.StatusUnauthorized && c.listPath == "/api/account/nodes" {
			return fmt.Errorf("sign in again with muxd login %s", c.baseURL)
		}
		return fmt.Errorf("HTTP %d", resp.StatusCode)
	}
	return json.NewDecoder(resp.Body).Decode(destination)
}
