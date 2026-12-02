// Copyright (c) 2026 muxd.sh by Bata Labs
// SPDX-License-Identifier: MIT

package hub

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"
)

// dispatchClientTimeout leaves the Hub time to report its own timeout.
const dispatchClientTimeout = dispatchTimeout + time.Minute

// Peers lists the workers the owner of sessionID may hand work to. It works
// only for a worker enrolled with a shared Hub.
func (c *NodeClient) Peers(ctx context.Context, sessionID string) ([]PeerWorker, error) {
	if !c.enrolled {
		return nil, fmt.Errorf("listing workers: this worker is not enrolled with a shared Hub")
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.baseURL+"/api/worker/peers?session="+url.QueryEscape(sessionID), nil)
	if err != nil {
		return nil, fmt.Errorf("creating peers request: %w", err)
	}
	req.Header.Set("Authorization", "Bearer "+c.hubToken)
	resp, err := c.client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("listing workers: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("listing workers: %w", hubRefusal(resp))
	}
	var peers []PeerWorker
	if err := json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&peers); err != nil {
		return nil, fmt.Errorf("decoding worker list: %w", err)
	}
	return peers, nil
}

// Dispatch asks the Hub to run a prompt on another worker for the owner of
// req.Session and waits for the remote turn to finish.
func (c *NodeClient) Dispatch(ctx context.Context, req DispatchRequest) (DispatchResult, error) {
	if !c.enrolled {
		return DispatchResult{}, fmt.Errorf("dispatching: this worker is not enrolled with a shared Hub")
	}
	body, err := json.Marshal(req)
	if err != nil {
		return DispatchResult{}, fmt.Errorf("encoding dispatch request: %w", err)
	}
	httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost, c.baseURL+"/api/worker/dispatch", bytes.NewReader(body))
	if err != nil {
		return DispatchResult{}, fmt.Errorf("creating dispatch request: %w", err)
	}
	httpReq.Header.Set("Authorization", "Bearer "+c.hubToken)
	httpReq.Header.Set("Content-Type", "application/json")
	client := &http.Client{Timeout: dispatchClientTimeout, CheckRedirect: noHubRedirect, Transport: c.client.Transport}
	resp, err := client.Do(httpReq)
	if err != nil {
		return DispatchResult{}, fmt.Errorf("dispatching: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return DispatchResult{}, fmt.Errorf("dispatching: %w", hubRefusal(resp))
	}
	var result DispatchResult
	if err := json.NewDecoder(io.LimitReader(resp.Body, 8*maxDispatchOutput)).Decode(&result); err != nil {
		return DispatchResult{}, fmt.Errorf("decoding dispatch result: %w", err)
	}
	return result, nil
}

// HubRefusalError is a non-success Hub response with its plain-text reason.
type HubRefusalError struct {
	Status  int
	Message string
}

func (e *HubRefusalError) Error() string {
	if e.Message == "" {
		return fmt.Sprintf("Hub returned HTTP %d", e.Status)
	}
	return fmt.Sprintf("Hub refused (HTTP %d): %s", e.Status, e.Message)
}

func hubRefusal(resp *http.Response) error {
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 1024))
	return &HubRefusalError{Status: resp.StatusCode, Message: strings.TrimSpace(string(raw))}
}
