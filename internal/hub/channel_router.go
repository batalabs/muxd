// Copyright (c) 2026 muxd.sh by Bata Labs
// SPDX-License-Identifier: MIT

package hub

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/batalabs/muxd/internal/domain"
)

// ChannelRouter connects communication channels to worker agent sessions.
// It routes inbound messages from channels to workers and sends worker
// responses back through the originating channel.
type ChannelRouter struct {
	hub      *Hub
	channels map[string]Channel // "slack" → SlackChannel, etc.
	agents   map[string]*runningChannel
	mu       sync.RWMutex
	// base is the routing lifetime set by Start, so agent channels added
	// later run until Stop like the ones present at Start.
	base    context.Context
	cancel  context.CancelFunc
	stopped bool
	busy    agentBusy // agents handling a message right now
}

// NewChannelRouter creates a new router for the given hub.
func NewChannelRouter(h *Hub) *ChannelRouter {
	return &ChannelRouter{
		hub:      h,
		channels: make(map[string]Channel),
		agents:   make(map[string]*runningChannel),
	}
}

// AddChannel registers a channel for message routing.
func (r *ChannelRouter) AddChannel(ch Channel) {
	r.mu.Lock()
	r.channels[ch.Type()] = ch
	r.mu.Unlock()
}

// Start begins routing messages on all registered channels. It returns at
// once; the channels run until ctx is canceled or Stop is called. Start after
// Stop does nothing.
func (r *ChannelRouter) Start(ctx context.Context) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.stopped || r.base != nil {
		return
	}
	r.base, r.cancel = context.WithCancel(ctx)
	for _, ch := range r.channels {
		go r.routeChannel(r.base, ch)
	}
	for _, run := range r.agents {
		run.start(r, r.base)
	}
	if n := len(r.channels) + len(r.agents); n > 0 {
		r.hub.logf("channel router started with %d channels", n)
	}
}

// Stop shuts down all channels.
func (r *ChannelRouter) Stop() {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.stopped = true
	if r.cancel != nil {
		r.cancel()
	}
	for _, ch := range r.channels {
		ch.Stop()
	}
	for id, run := range r.agents {
		run.stop()
		delete(r.agents, id)
	}
}

func (r *ChannelRouter) routeChannel(ctx context.Context, ch Channel) {
	incoming, err := ch.Start(ctx)
	if err != nil {
		r.hub.logf("channel %s: start failed: %v", ch.Type(), err)
		return
	}

	for {
		select {
		case <-ctx.Done():
			return
		case msg, ok := <-incoming:
			if !ok {
				return
			}
			go r.handleInbound(ctx, ch, msg)
		}
	}
}

// handleInbound processes a single inbound message from a channel:
//  1. Find the worker this message is for
//  2. Submit the message to the worker's agent session on a daemon node
//  3. Route the agent's response back through the originating channel
func (r *ChannelRouter) handleInbound(ctx context.Context, ch Channel, msg ChannelMessage) {
	worker, err := r.findWorkerForMessage(msg)
	if err != nil {
		r.hub.logf("channel router: no worker for message from %s/%s: %v",
			ch.Type(), msg.From, err)
		return
	}

	r.hub.logf("channel: %s message for worker %q from %s",
		ch.Type(), worker.Name, msg.From)

	// Ensure the worker has an active session
	sessionID, err := r.ensureWorkerSession(worker)
	if err != nil {
		r.hub.logf("channel router: failed to create session for worker %s: %v",
			worker.ID, err)
		return
	}

	// Build the prompt for the agent
	prompt := r.buildPrompt(msg, worker)

	// Update worker status
	if r.hub.store != nil {
		defer r.busy.begin(r.hub.store, worker.ID, worker.Status)()
	}

	// Log the inbound message as activity
	r.logActivity(worker.ID, "inbound", msg.Body, "received", msg.ChannelType)

	// Dispatch to a node, passing worker's tool scope for guardrails
	scope := ParseWorkerScope(worker.Scope)
	response, err := r.dispatchToNode(ctx, worker.NodeID, sessionID, prompt, worker.ToolScope, scope)
	if err != nil {
		r.hub.logf("channel router: dispatch failed for worker %s: %v",
			worker.ID, err)
		r.logActivity(worker.ID, "error", err.Error(), "error", msg.ChannelType)
		return
	}

	if response == "" {
		return // agent chose not to respond
	}

	// Log the response as activity
	r.logActivity(worker.ID, "output", response, "sent", msg.ChannelType)

	// Send response back through the channel
	reply := ChannelMessage{
		ChannelType:    ch.Type(),
		ConversationID: msg.ConversationID,
		From:           worker.ID,
		FromName:       worker.Name,
		WorkerID:       worker.ID,
		Body:           response,
		IsDM:           msg.IsDM,
		Metadata:       msg.Metadata,
		Timestamp:      time.Now(),
	}

	if err := ch.Send(ctx, reply); err != nil {
		r.hub.logf("channel router: failed to send response via %s: %v",
			ch.Type(), err)
	}
}

// findWorkerForMessage resolves which worker should handle an incoming message.
// Currently matches by channel type. In the future, could route based on
// conversation ID, channel name, or mention.
func (r *ChannelRouter) findWorkerForMessage(msg ChannelMessage) (*domain.Worker, error) {
	if r.hub.store == nil {
		return nil, fmt.Errorf("store not configured")
	}

	// If the message specifies a worker ID, use that directly
	if msg.WorkerID != "" {
		w, err := r.hub.store.GetWorker(msg.WorkerID)
		if err != nil {
			return nil, fmt.Errorf("worker %s not found", msg.WorkerID)
		}
		return w, nil
	}

	// Find the first worker that has this channel configured
	workers, err := r.hub.store.ListWorkers()
	if err != nil {
		return nil, err
	}

	for i := range workers {
		// Check if the worker's triggers include this channel type
		if strings.Contains(workers[i].Triggers, msg.ChannelType) {
			return &workers[i], nil
		}
	}

	// Fallback: if there's only one worker, route to it
	if len(workers) == 1 {
		return &workers[0], nil
	}

	return nil, fmt.Errorf("no worker found for channel %s", msg.ChannelType)
}

// ensureWorkerSession makes sure the worker has an active agent session.
func (r *ChannelRouter) ensureWorkerSession(worker *domain.Worker) (string, error) {
	if worker.SessionID != "" {
		return worker.SessionID, nil
	}

	if r.hub.store == nil {
		return "", fmt.Errorf("store not configured")
	}

	sess, err := r.hub.store.CreateSession("", worker.Persona)
	if err != nil {
		return "", fmt.Errorf("creating session: %w", err)
	}

	if err := r.hub.store.UpdateWorkerSessionID(worker.ID, sess.ID); err != nil {
		return "", fmt.Errorf("updating worker session: %w", err)
	}

	worker.SessionID = sess.ID
	r.hub.logf("created session %s for worker %s", sess.ID, worker.Name)
	return sess.ID, nil
}

// buildPrompt constructs the agent prompt from a channel message and worker persona.
func (r *ChannelRouter) buildPrompt(msg ChannelMessage, worker *domain.Worker) string {
	var sb strings.Builder

	sb.WriteString(msg.Body)

	// Add channel context so the agent knows where the message came from
	fmt.Fprintf(&sb, "\n\n[Context: message from %s on %s", msg.FromName, msg.ChannelType)
	if !msg.IsDM {
		sb.WriteString(" (channel/group message)")
	}
	if msg.ConversationID != "" {
		fmt.Fprintf(&sb, ", conversation: %s", msg.ConversationID)
	}
	sb.WriteString("]")

	return sb.String()
}

// dispatchToNode sends a prompt to a worker's session on an online daemon node
// and returns the agent's response. toolScope is a JSON array of allowed tool names.
// If nodeID is non-empty, the prompt is dispatched to that specific node; otherwise
// the first online node is used as a fallback.
func (r *ChannelRouter) dispatchToNode(ctx context.Context, nodeID, sessionID, prompt, toolScope string, scope WorkerScope) (string, error) {
	nodes := r.hub.listNodes()
	if len(nodes) == 0 {
		return "", fmt.Errorf("no online nodes")
	}

	var node *Node

	if nodeID != "" {
		// Worker has a pinned node — find it by ID
		for _, n := range nodes {
			if n.ID == nodeID {
				node = n
				break
			}
		}
		if node == nil {
			return "", fmt.Errorf("pinned node %s not found", nodeID)
		}
		if node.Status != StatusOnline {
			return "", fmt.Errorf("pinned node %s is offline (status: %s)", nodeID, node.Status)
		}
	} else {
		// No pinned node — fall back to first online node
		for _, n := range nodes {
			if n.Status == StatusOnline {
				node = n
				break
			}
		}
		if node == nil {
			return "", fmt.Errorf("no online nodes")
		}
	}

	// Submit the prompt to the session via the daemon's API
	url := node.origin() + "/api/sessions/" + sessionID + "/submit"

	payload, _ := json.Marshal(map[string]any{
		"text":       prompt,
		"tool_scope": toolScope,
		"max_tokens": scope.MaxTokensPerTurn,
		"max_cost":   scope.MaxCostPerDay,
		"max_iters":  scope.MaxIterations,
	})
	req, err := http.NewRequestWithContext(ctx, "POST", url, strings.NewReader(string(payload)))
	if err != nil {
		return "", fmt.Errorf("creating request: %w", err)
	}
	req.Header.Set("Idempotency-Key", domain.NewUUID())
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+node.Token)

	client := r.hub.workerClient(5 * time.Minute)
	resp, err := client.Do(req)
	if err != nil {
		return "", fmt.Errorf("dispatching to node %s: %w", node.ID, err)
	}
	defer resp.Body.Close()

	body, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("node %s returned %d: %s", node.ID, resp.StatusCode, string(body))
	}

	// The response contains the agent's text output
	var result struct {
		Response string `json:"response"`
	}
	if err := json.Unmarshal(body, &result); err != nil {
		// If the response isn't JSON, return the raw text
		text := strings.TrimSpace(string(body))
		if text == "" {
			return "", nil
		}
		return text, nil
	}

	return result.Response, nil
}

// logActivity creates a worker activity record.
func (r *ChannelRouter) logActivity(workerID, kind, content, status, channelType string) {
	if r.hub.store == nil {
		return
	}

	metadata, _ := json.Marshal(map[string]string{"channel": channelType})

	activity := &domain.WorkerActivity{
		WorkerID: workerID,
		Kind:     kind,
		Content:  content,
		Status:   status,
		Metadata: string(metadata),
	}

	if err := r.hub.store.CreateWorkerActivity(activity); err != nil {
		r.hub.logf("failed to log worker activity: %v", err)
	}
}
