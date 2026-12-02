// Copyright (c) 2026 muxd.sh by Bata Labs
// SPDX-License-Identifier: MIT

package hub

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"time"
)

const nodeClientTimeout = 10 * time.Second

// NodeClient is used by muxd daemon instances to communicate with the hub.
type NodeClient struct {
	baseURL   string
	hubToken  string
	nodeToken string
	client    *http.Client
	enrolled  bool
}

// NewEnrolledNodeClient uses worker-scoped routes on the account Hub.
func NewEnrolledNodeClient(hubURL, credential, nodeToken string) *NodeClient {
	c := NewNodeClient(hubURL, credential, nodeToken)
	c.enrolled = true
	c.client.CheckRedirect = noHubRedirect
	c.client.Transport = workerHubTransport(hubURL)
	return c
}

func noHubRedirect(_ *http.Request, _ []*http.Request) error { return http.ErrUseLastResponse }

// NewNodeClient creates a client for node-to-hub communication.
func NewNodeClient(hubURL, hubToken, nodeToken string) *NodeClient {
	return &NodeClient{
		baseURL:   hubURL,
		hubToken:  hubToken,
		nodeToken: nodeToken,
		client:    &http.Client{Timeout: nodeClientTimeout},
	}
}

// NodeInfo holds runtime capabilities sent during registration and heartbeats.
type NodeInfo struct {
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

// Register registers this node with the hub. Returns the assigned node ID.
func (c *NodeClient) Register(name, host string, port int, version string, info ...NodeInfo) (string, error) {
	regReq := registerRequest{
		Name:    name,
		Host:    host,
		Port:    port,
		Token:   c.nodeToken,
		Version: version,
	}
	if len(info) > 0 {
		regReq.Platform = info[0].Platform
		regReq.Arch = info[0].Arch
		regReq.Provider = info[0].Provider
		regReq.Model = info[0].Model
		regReq.Tools = info[0].Tools
		regReq.MCPTools = info[0].MCPTools
		regReq.InstanceID = info[0].InstanceID
		regReq.Workspace = info[0].Workspace
		regReq.Engines = info[0].Engines
	}
	body, err := json.Marshal(regReq)
	if err != nil {
		return "", fmt.Errorf("marshaling register request: %w", err)
	}

	path := "/api/hub/nodes/register"
	if c.enrolled {
		path = "/api/worker/register"
	}
	req, err := http.NewRequest("POST", c.baseURL+path, bytes.NewReader(body))
	if err != nil {
		return "", fmt.Errorf("creating register request: %w", err)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+c.hubToken)

	resp, err := c.client.Do(req)
	if err != nil {
		return "", fmt.Errorf("registering with hub: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusCreated {
		if c.enrolled {
			if resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden {
				return "", ErrWorkerAccess
			}
			return "", fmt.Errorf("worker registration failed: HTTP %d", resp.StatusCode)
		}
		var errResp map[string]string
		json.NewDecoder(resp.Body).Decode(&errResp)
		return "", fmt.Errorf("hub register failed (%d): %s", resp.StatusCode, errResp["error"])
	}

	var result struct {
		ID string `json:"id"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&result); err != nil {
		return "", fmt.Errorf("decoding register response: %w", err)
	}
	return result.ID, nil
}

// PushMemory sends memory facts to the hub for shared storage.
func (c *NodeClient) PushMemory(facts map[string]string) error {
	body, err := json.Marshal(map[string]any{"facts": facts})
	if err != nil {
		return fmt.Errorf("marshaling memory: %w", err)
	}

	req, err := http.NewRequest("PUT", c.baseURL+"/api/hub/memory", bytes.NewReader(body))
	if err != nil {
		return fmt.Errorf("creating push memory request: %w", err)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+c.hubToken)

	resp, err := c.client.Do(req)
	if err != nil {
		return fmt.Errorf("pushing hub memory: %w", err)
	}
	resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("hub memory push failed: %d", resp.StatusCode)
	}
	return nil
}

// IngestLog sends a log entry to the hub for centralized log viewing.
func (c *NodeClient) IngestLog(nodeID, level, message string) error {
	body, err := json.Marshal(map[string]string{
		"node_id": nodeID,
		"level":   level,
		"message": message,
	})
	if err != nil {
		return err
	}
	path := "/api/hub/logs"
	if c.enrolled {
		path = c.workerPath(nodeID, "logs")
	}
	req, err := http.NewRequest("POST", c.baseURL+path, bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+c.hubToken)
	resp, err := c.client.Do(req)
	if err != nil {
		return err
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusCreated {
		return fmt.Errorf("hub log push failed: HTTP %d", resp.StatusCode)
	}
	return nil
}

func (c *NodeClient) workerPath(id, action string) string {
	if c.enrolled {
		return "/api/worker/" + id + "/" + action
	}
	return "/api/hub/nodes/" + id + "/" + action
}

// Heartbeat sends a liveness signal to the hub, optionally refreshing capabilities.
func (c *NodeClient) Heartbeat(nodeID string, info ...NodeInfo) error {
	var bodyReader *bytes.Reader
	if len(info) > 0 {
		b, _ := json.Marshal(info[0])
		bodyReader = bytes.NewReader(b)
	}

	var req *http.Request
	var err error
	if bodyReader != nil {
		req, err = http.NewRequest("POST", c.baseURL+c.workerPath(nodeID, "heartbeat"), bodyReader)
		if err != nil {
			return fmt.Errorf("creating heartbeat request: %w", err)
		}
		req.Header.Set("Content-Type", "application/json")
	} else {
		req, err = http.NewRequest("POST", c.baseURL+c.workerPath(nodeID, "heartbeat"), nil)
		if err != nil {
			return fmt.Errorf("creating heartbeat request: %w", err)
		}
	}
	req.Header.Set("Authorization", "Bearer "+c.hubToken)

	resp, err := c.client.Do(req)
	if err != nil {
		return fmt.Errorf("sending heartbeat: %w", err)
	}
	resp.Body.Close()
	if c.enrolled && (resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden) {
		return ErrWorkerAccess
	}
	if resp.StatusCode == http.StatusNotFound {
		return errNodePurged
	}
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("hub heartbeat failed: %d", resp.StatusCode)
	}
	return nil
}

// errNodePurged is returned when the hub no longer recognizes this node.
var errNodePurged = fmt.Errorf("node not found on hub (purged)")

// ErrWorkerAccess means the Hub rejected or revoked an enrolled worker.
var ErrWorkerAccess = fmt.Errorf("Hub rejected worker credentials")

// MarkOffline preserves the node identity across graceful daemon shutdowns.
func (c *NodeClient) MarkOffline(id string) error {
	req, err := http.NewRequest(http.MethodPost, c.baseURL+c.workerPath(id, "offline"), nil)
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+c.hubToken)
	response, err := c.client.Do(req)
	if err != nil {
		return err
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusNoContent {
		return fmt.Errorf("marking node offline: HTTP %d", response.StatusCode)
	}
	return nil
}

// IsNodePurgedError reports whether the error indicates the node was purged from the hub.
func IsNodePurgedError(err error) bool {
	return err == errNodePurged
}

// RenewCertificate asks the Hub's built-in CA for a new certificate for this
// worker's approved endpoint, for the key behind csr (base64 DER). It
// returns the certificate chain, PEM encoded.
func (c *NodeClient) RenewCertificate(id, csr string) (string, error) {
	body, err := json.Marshal(map[string]string{"csr": csr})
	if err != nil {
		return "", err
	}
	req, err := http.NewRequest(http.MethodPost, c.baseURL+c.workerPath(id, "certificate"), bytes.NewReader(body))
	if err != nil {
		return "", err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+c.hubToken)
	resp, err := c.client.Do(req)
	if err != nil {
		return "", fmt.Errorf("renewing the worker certificate: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("renewing the worker certificate: HTTP %d", resp.StatusCode)
	}
	var result struct{ Certificate string }
	if err := json.NewDecoder(io.LimitReader(resp.Body, 16<<10)).Decode(&result); err != nil {
		return "", fmt.Errorf("renewing the worker certificate: %w", err)
	}
	return result.Certificate, nil
}
