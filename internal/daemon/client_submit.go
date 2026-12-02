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
	"time"

	"github.com/batalabs/muxd/internal/domain"
)

// SubmitImage is an image attachment for the submit API.
type SubmitImage struct {
	Path      string `json:"path"`
	MediaType string `json:"media_type"`
	Data      string `json:"data"` // base64
}

// Submit sends a user message and streams SSE events back via the callback.
// This call blocks until the turn is complete.
// The mode parameter controls which tools are available: "code" (all tools),
// "ask" (read-only), or "architect" (planning).
func (c *DaemonClient) Submit(sessionID, text string, images []SubmitImage, mode string, onEvent func(SSEEvent)) error {
	payload := map[string]any{"text": text}
	if len(images) > 0 {
		payload["images"] = images
	}
	if mode != "" {
		payload["mode"] = mode
	}
	body, _ := json.Marshal(payload)
	key := domain.NewUUID()
	// No timeout for long-running submit
	client := &http.Client{CheckRedirect: c.httpClient.CheckRedirect, Transport: c.httpClient.Transport}
	// A canceled turn can take a moment to stop. While the worker still has
	// it, it refuses a new message as busy; wait for it instead of failing.
	deadline := time.Now().Add(c.busyWait())
	for {
		req, err := http.NewRequest("POST", c.baseURL+"/api/sessions/"+sessionID+"/submit", bytes.NewReader(body))
		if err != nil {
			return fmt.Errorf("creating request: %w", err)
		}
		req.Header.Set("Idempotency-Key", key)
		req.Header.Set("Content-Type", "application/json")
		if token := c.AuthToken(); token != "" {
			req.Header.Set("Authorization", "Bearer "+token)
		}
		resp, err := client.Do(req)
		if err != nil {
			return fmt.Errorf("submitting: %w", err)
		}
		if resp.StatusCode == http.StatusOK {
			return readTurnStream(resp.Body, onEvent)
		}
		raw, _ := io.ReadAll(io.LimitReader(resp.Body, 64<<10))
		resp.Body.Close()
		if resp.StatusCode == http.StatusConflict && strings.Contains(string(raw), errSessionBusy) && time.Now().Before(deadline) {
			time.Sleep(busyRetryInterval)
			continue
		}
		if resp.StatusCode == http.StatusRequestEntityTooLarge {
			return submitTooLargeError(raw)
		}
		if resp.StatusCode == http.StatusConflict && strings.Contains(string(raw), errSessionBusy) {
			return errors.New("the previous turn is still stopping; send your message again in a moment")
		}
		return fmt.Errorf("submit failed (HTTP %d): %s", resp.StatusCode, string(raw))
	}
}

// errSessionBusy is the worker's answer while another turn holds the session.
const errSessionBusy = "another submission is active for this session"

// busyRetryInterval is how often a refused submit is retried while the
// previous turn stops; busyWaitLimit is how long it keeps trying.
const (
	busyRetryInterval = 500 * time.Millisecond
	busyWaitLimit     = 20 * time.Second
)

func (c *DaemonClient) busyWait() time.Duration {
	if c.busyWaitOverride > 0 {
		return c.busyWaitOverride
	}
	return busyWaitLimit
}

// Cancel cancels the running agent loop for a session.
func (c *DaemonClient) Cancel(sessionID string) error {
	req, err := http.NewRequest(http.MethodPost, c.baseURL+"/api/sessions/"+sessionID+"/cancel", nil)
	if err != nil {
		return fmt.Errorf("creating request: %w", err)
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := c.do(req)
	if err != nil {
		return fmt.Errorf("canceling: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		raw, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
		message := strings.TrimSpace(string(raw))
		var body struct {
			Error string `json:"error"`
		}
		if json.Unmarshal(raw, &body) == nil && body.Error != "" {
			message = body.Error
		}
		return fmt.Errorf("canceling: HTTP %d: %s", resp.StatusCode, message)
	}
	return nil
}

// RestoreWorktree asks the daemon to undo or redo a checkpoint for the session.
func (c *DaemonClient) RestoreWorktree(sessionID string, redo bool) (int, error) {
	action := "undo"
	if redo {
		action = "redo"
	}
	req, err := http.NewRequest(http.MethodPost, c.baseURL+"/api/sessions/"+sessionID+"/"+action, nil)
	if err != nil {
		return 0, err
	}
	resp, err := c.do(req)
	if err != nil {
		return 0, err
	}
	defer resp.Body.Close()
	var result struct {
		Turn  int    `json:"turn"`
		Error string `json:"error"`
	}
	if resp.StatusCode == http.StatusNotFound {
		return 0, fmt.Errorf("the connected worker does not support %s for this session", action)
	}
	if err := json.NewDecoder(resp.Body).Decode(&result); err != nil {
		return 0, fmt.Errorf("%s returned HTTP %d: %w", action, resp.StatusCode, err)
	}
	if resp.StatusCode != http.StatusOK {
		return 0, fmt.Errorf("%s", result.Error)
	}
	return result.Turn, nil
}

// SendAskResponse sends the user's answer to a pending ask_user question.
func (c *DaemonClient) SendAskResponse(sessionID, askID, answer string) error {
	body, _ := json.Marshal(map[string]string{
		"ask_id": askID,
		"answer": answer,
	})
	req, err := http.NewRequest(http.MethodPost, c.baseURL+"/api/sessions/"+sessionID+"/ask-response", bytes.NewReader(body))
	if err != nil {
		return fmt.Errorf("creating request: %w", err)
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := c.do(req)
	if err != nil {
		return fmt.Errorf("sending ask response: %w", err)
	}
	resp.Body.Close()
	return nil
}

// Consult sends a summary to the daemon's consult endpoint and returns the
// model name and response text.
func (c *DaemonClient) Consult(sessionID, summary string) (model, response string, err error) {
	body, _ := json.Marshal(map[string]string{"summary": summary})
	req, reqErr := http.NewRequest(http.MethodPost, c.baseURL+"/api/sessions/"+sessionID+"/consult", bytes.NewReader(body))
	if reqErr != nil {
		return "", "", fmt.Errorf("creating request: %w", reqErr)
	}
	req.Header.Set("Content-Type", "application/json")

	// Use a longer timeout for consult calls since they invoke an LLM.
	client := &http.Client{Timeout: 120 * time.Second, CheckRedirect: c.httpClient.CheckRedirect, Transport: c.httpClient.Transport}
	if token := c.AuthToken(); token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	resp, doErr := client.Do(req)
	if doErr != nil {
		return "", "", fmt.Errorf("consult: %w", doErr)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		var errResp struct {
			Error string `json:"error"`
		}
		_ = json.NewDecoder(resp.Body).Decode(&errResp)
		return "", "", fmt.Errorf("consult: %s", errResp.Error)
	}

	var result struct {
		Model    string `json:"model"`
		Response string `json:"response"`
	}
	if decErr := json.NewDecoder(resp.Body).Decode(&result); decErr != nil {
		return "", "", fmt.Errorf("consult: parsing response: %w", decErr)
	}
	return result.Model, result.Response, nil
}

// ErrSubmitTooLarge is wrapped by Submit when the worker or Hub refuses a
// message for its size.
var ErrSubmitTooLarge = errors.New("message too large")

// submitTooLargeError turns a 413 body into a plain message: the worker's
// JSON error, a Hub's plain-text one, or a default naming the limit.
func submitTooLargeError(raw []byte) error {
	var body struct {
		Error string `json:"error"`
	}
	msg := strings.TrimSpace(string(raw))
	if json.Unmarshal(raw, &body) == nil && body.Error != "" {
		msg = body.Error
	}
	if !strings.Contains(msg, "too large") {
		msg = submitTooLargeMessage
	}
	return fmt.Errorf("%w%s", ErrSubmitTooLarge, strings.TrimPrefix(msg, ErrSubmitTooLarge.Error()))
}

// readTurnStream reads a turn's events until the worker ends the turn. A
// stream that stops first, cleanly or by going silent, is ErrTurnInterrupted,
// so the terminal stops waiting instead of showing the turn as running.
func readTurnStream(body io.ReadCloser, onEvent func(SSEEvent)) error {
	watch := watchStream(body, streamSilenceLimit)
	defer watch.Close()
	ended := false
	err := ParseSSEStream(watch, func(evt SSEEvent) {
		if turnEnded(evt.Type) {
			ended = true
		}
		onEvent(evt)
	})
	if ended {
		return err
	}
	if err != nil && !watch.silent.Load() {
		return fmt.Errorf("%w (%v)", ErrTurnInterrupted, err)
	}
	return ErrTurnInterrupted
}
