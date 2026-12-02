// Copyright (c) 2026 muxd.sh by Bata Labs
// SPDX-License-Identifier: MIT

package hub

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"strconv"
	"time"
)

type ingestLogRequest struct {
	Level   string `json:"level"`
	Message string `json:"message"`
	NodeID  string `json:"node_id"`
}

func (h *Hub) handleIngestLog(w http.ResponseWriter, r *http.Request) {
	var req ingestLogRequest
	// The bulk cap leaves room for enrolledWorkerLog, which re-encodes a
	// 64 KiB body and can grow it through JSON escaping.
	if !decodeHubJSON(w, r, maxHubBulkJSON, &req) {
		return
	}
	if req.Message == "" {
		writeHubJSON(w, http.StatusBadRequest, map[string]string{"error": "message is required"})
		return
	}
	level := req.Level
	if level == "" {
		level = "info"
	}

	// Look up node name
	nodeName := ""
	if req.NodeID != "" {
		if n := h.getNode(req.NodeID); n != nil {
			nodeName = n.Name
		}
	}

	id := generateLogID()
	now := time.Now().UTC()
	_, err := h.db.Exec(
		`INSERT INTO hub_logs (id, node_id, level, message, created_at) VALUES (?, ?, ?, ?, ?)`,
		id, req.NodeID, level, req.Message, now.Format(time.RFC3339),
	)
	if err != nil {
		writeHubJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}

	entry := LogEntry{
		NodeID:    req.NodeID,
		NodeName:  nodeName,
		Level:     level,
		Message:   req.Message,
		CreatedAt: now,
	}
	h.logBroker.publish(entry)
	writeHubJSON(w, http.StatusCreated, map[string]string{"status": "ok"})
}

func (h *Hub) handleListLogs(w http.ResponseWriter, r *http.Request) {
	limitStr := r.URL.Query().Get("limit")
	limit := 100
	if n, err := strconv.Atoi(limitStr); err == nil && n > 0 && n <= 1000 {
		limit = n
	}

	level := r.URL.Query().Get("level")

	query := `SELECT l.id, l.node_id, COALESCE(n.name, ''), l.level, l.message, l.created_at
		FROM hub_logs l LEFT JOIN nodes n ON l.node_id = n.id`
	args := []any{}

	if level != "" {
		query += ` WHERE l.level = ?`
		args = append(args, level)
	}
	query += ` ORDER BY l.created_at DESC LIMIT ?`
	args = append(args, limit)

	rows, err := h.db.Query(query, args...)
	if err != nil {
		writeHubJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}
	defer rows.Close()

	var results []LogEntry
	for rows.Next() {
		var e LogEntry
		var id, createdAt string
		if err := rows.Scan(&id, &e.NodeID, &e.NodeName, &e.Level, &e.Message, &createdAt); err != nil {
			continue
		}
		e.CreatedAt, _ = time.Parse(time.RFC3339, createdAt)
		results = append(results, e)
	}
	if results == nil {
		results = []LogEntry{}
	}
	writeHubJSON(w, http.StatusOK, results)
}

func (h *Hub) handleLogStream(w http.ResponseWriter, r *http.Request) {
	flusher, ok := w.(http.Flusher)
	if !ok {
		writeHubJSON(w, http.StatusInternalServerError, map[string]string{"error": "streaming not supported"})
		return
	}

	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("Connection", "keep-alive")
	flusher.Flush()

	ch := h.logBroker.subscribe()
	defer h.logBroker.unsubscribe(ch)

	for {
		select {
		case entry, ok := <-ch:
			if !ok {
				return
			}
			data, err := json.Marshal(entry)
			if err != nil {
				continue
			}
			fmt.Fprintf(w, "event: log\ndata: %s\n\n", data)
			flusher.Flush()
		case <-r.Context().Done():
			return
		case <-h.done:
			// Server.Shutdown waits for active requests but does not cancel them.
			return
		}
	}
}

func generateLogID() string {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		return ""
	}
	return hex.EncodeToString(b[:])
}
