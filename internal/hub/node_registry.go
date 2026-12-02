// Copyright (c) 2026 muxd.sh by Bata Labs
// SPDX-License-Identifier: MIT

package hub

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"time"
)

// NodeCapabilities holds runtime information reported by a node.
type NodeCapabilities struct {
	Platform   string
	Arch       string
	Provider   string
	Model      string
	Tools      []string
	MCPTools   []string
	InstanceID string
	Engines    []string
}

func (c NodeCapabilities) applyTo(n *Node) {
	if c.Platform != "" {
		n.Platform = c.Platform
	}
	if c.Arch != "" {
		n.Arch = c.Arch
	}
	if c.Provider != "" {
		n.Provider = c.Provider
	}
	if c.Model != "" {
		n.Model = c.Model
	}
	if len(c.Tools) > 0 {
		n.Tools = c.Tools
	}
	if len(c.MCPTools) > 0 {
		n.MCPTools = c.MCPTools
	}
	if c.InstanceID != "" {
		n.InstanceID = c.InstanceID
	}
	if c.Engines != nil {
		n.Engines = append([]string(nil), c.Engines...)
	}
}

func (h *Hub) registerNode(name, host string, port int, token, version string, caps NodeCapabilities) (*Node, error) {
	now := time.Now().UTC()
	engines := caps.Engines
	if engines == nil {
		engines = []string{"native"}
	}
	caps.Engines = engines
	encoded, _ := json.Marshal(engines)

	if existingID := h.matchRegisteredNode(name, token, caps.InstanceID); existingID != "" {
		if _, err := h.db.Exec(
			`UPDATE nodes SET host = ?, port = ?, token = ?, version = ?, status = ?, last_seen_at = ?, instance_id = CASE WHEN ? = '' THEN instance_id ELSE ? END, engines_json = ? WHERE id = ?`,
			host, port, token, version, string(StatusOnline), now.Format(time.RFC3339), caps.InstanceID, caps.InstanceID, string(encoded), existingID,
		); err != nil {
			return nil, fmt.Errorf("updating node: %w", err)
		}
		h.mu.Lock()
		if n, ok := h.nodes[existingID]; ok {
			n.Host = host
			n.Port = port
			n.Token = token
			n.Version = version
			n.Status = StatusOnline
			n.LastSeenAt = now
			caps.applyTo(n)
		}
		h.mu.Unlock()
		h.logf("node re-registered: %s (%s:%d)", existingID, host, port)
		return h.getNode(existingID), nil
	}

	id := caps.InstanceID
	if id == "" {
		id = generateNodeID()
	}
	node := &Node{
		ID:           id,
		Name:         name,
		Host:         host,
		Port:         port,
		Token:        token,
		Version:      version,
		Status:       StatusOnline,
		RegisteredAt: now,
		LastSeenAt:   now,
	}
	caps.applyTo(node)

	_, err := h.db.Exec(
		`INSERT INTO nodes (id, name, host, port, token, version, status, registered_at, last_seen_at, instance_id, engines_json)
		 VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		node.ID, node.Name, node.Host, node.Port, node.Token, node.Version,
		string(node.Status),
		node.RegisteredAt.Format(time.RFC3339),
		node.LastSeenAt.Format(time.RFC3339), node.InstanceID, string(encoded),
	)
	if err != nil {
		return nil, fmt.Errorf("inserting node: %w", err)
	}

	h.mu.Lock()
	h.nodes[id] = node
	h.mu.Unlock()

	h.logf("node registered: %s (%s:%d)", id, host, port)
	return node, nil
}

func (h *Hub) matchRegisteredNode(name, token, instanceID string) string {
	h.mu.RLock()
	defer h.mu.RUnlock()
	var legacyID string
	for _, node := range h.nodes {
		if instanceID != "" && node.InstanceID == instanceID {
			return node.ID
		}
		if node.InstanceID == "" && node.Name == name && (instanceID == "" || node.Token == token) {
			legacyID = node.ID
		}
	}
	return legacyID
}

func (h *Hub) deregisterNode(id string) error {
	_, err := h.db.Exec(`DELETE FROM nodes WHERE id = ?`, id)
	if err != nil {
		return fmt.Errorf("deleting node: %w", err)
	}
	h.mu.Lock()
	delete(h.nodes, id)
	h.mu.Unlock()
	h.logf("node deregistered: %s", id)
	return nil
}

func (h *Hub) touchNode(id string, caps NodeCapabilities) error {
	now := time.Now().UTC()
	_, err := h.db.Exec(
		`UPDATE nodes SET last_seen_at = ?, status = ? WHERE id = ?`,
		now.Format(time.RFC3339), string(StatusOnline), id,
	)
	if err != nil {
		return fmt.Errorf("touching node: %w", err)
	}
	h.mu.Lock()
	if n, ok := h.nodes[id]; ok {
		n.LastSeenAt = now
		n.Status = StatusOnline
		caps.applyTo(n)
	}
	h.mu.Unlock()
	return nil
}

func (h *Hub) markNodeOffline(id string) error {
	if _, err := h.db.Exec("UPDATE nodes SET status = ? WHERE id = ?", StatusOffline, id); err != nil {
		return err
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	if node := h.nodes[id]; node != nil {
		node.Status = StatusOffline
	}
	return nil
}

func (h *Hub) getNode(id string) *Node {
	h.mu.RLock()
	defer h.mu.RUnlock()
	if node := h.nodes[id]; node != nil {
		copy := *node
		return &copy
	}
	return nil
}

func (h *Hub) renameNode(id, name string) error {
	if _, err := h.db.Exec("UPDATE nodes SET name = ? WHERE id = ?", name, id); err != nil {
		return err
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	if node := h.nodes[id]; node != nil {
		node.Name = name
	}
	return nil
}

func (h *Hub) listNodes() []*Node {
	h.mu.RLock()
	defer h.mu.RUnlock()
	nodes := make([]*Node, 0, len(h.nodes))
	for _, n := range h.nodes {
		copy := *n
		nodes = append(nodes, &copy)
	}
	return nodes
}

func (h *Hub) startHealthChecker() {
	ticker := time.NewTicker(healthCheckInterval)
	defer ticker.Stop()
	for {
		select {
		case <-ticker.C:
			h.sweepOfflineNodes()
		case <-h.done:
			return
		}
	}
}

func (h *Hub) sweepOfflineNodes() {
	now := time.Now().UTC()
	offlineAt := now.Add(-offlineCutoff)
	purgeAt := now.Add(-purgeCutoff)
	h.mu.Lock()
	defer h.mu.Unlock()
	for id, n := range h.nodes {
		if n.Status == StatusOnline && n.LastSeenAt.Before(offlineAt) {
			n.Status = StatusOffline
			if _, err := h.db.Exec(`UPDATE nodes SET status = ? WHERE id = ?`, string(StatusOffline), n.ID); err != nil {
				h.logf("marking node %s offline: %v", n.ID, err)
			}
			h.logf("node %s marked offline (last seen %s)", n.ID, n.LastSeenAt.Format(time.RFC3339))
		} else if n.Status == StatusOffline && n.LastSeenAt.Before(purgeAt) {
			// Purge nodes that have been offline for over 1 hour.
			if _, err := h.db.Exec(`DELETE FROM nodes WHERE id = ?`, id); err != nil {
				h.logf("purging node %s: %v", id, err)
				continue
			}
			delete(h.nodes, id)
			h.logf("node %s purged (offline since %s)", id, n.LastSeenAt.Format(time.RFC3339))
		}
	}
}

func (h *Hub) loadNodes() {
	// Purge stale nodes on startup -nodes offline for over 1 hour.
	purgeAt := time.Now().UTC().Add(-purgeCutoff)
	if _, err := h.db.Exec(`DELETE FROM nodes WHERE status = ? AND last_seen_at < ?`,
		string(StatusOffline), purgeAt.Format(time.RFC3339)); err != nil {
		h.logf("purging stale nodes: %v", err)
	}

	// Mark all remaining nodes as offline on startup -they must re-register
	// or heartbeat to prove they're alive.
	if _, err := h.db.Exec(`UPDATE nodes SET status = ?`, string(StatusOffline)); err != nil {
		h.logf("marking nodes offline: %v", err)
	}

	rows, err := h.db.Query(`SELECT id, name, host, port, token, version, status, registered_at, last_seen_at, instance_id, engines_json, endpoint, workspace FROM nodes`)
	if err != nil {
		h.logf("loading nodes: %v", err)
		return
	}
	defer rows.Close()
	for rows.Next() {
		var n Node
		var status, regAt, seenAt, engines string
		if err := rows.Scan(&n.ID, &n.Name, &n.Host, &n.Port, &n.Token, &n.Version, &status, &regAt, &seenAt, &n.InstanceID, &engines, &n.Endpoint, &n.Workspace); err != nil {
			h.logf("scanning node row: %v", err)
			continue
		}
		n.Status = NodeStatus(status)
		_ = json.Unmarshal([]byte(engines), &n.Engines)
		// LastSeenAt stays the worker's last recorded contact: a restart
		// is not contact, so it is never reset to the load time.
		n.RegisteredAt = parseNodeTime(regAt)
		n.LastSeenAt = parseNodeTime(seenAt)
		h.nodes[n.ID] = &n
	}
	h.debugf("loaded %d workers from database", len(h.nodes))
}

// parseNodeTime reads a stored node time: RFC 3339 as the registry writes
// it, or SQLite's datetime('now') text that the column default leaves. An
// unreadable value is the zero time, which pages show as unknown.
func parseNodeTime(s string) time.Time {
	for _, layout := range []string{time.RFC3339Nano, time.DateTime} {
		if t, err := time.Parse(layout, s); err == nil {
			return t.UTC()
		}
	}
	return time.Time{}
}

func generateNodeID() string {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		return ""
	}
	return hex.EncodeToString(b[:])
}
