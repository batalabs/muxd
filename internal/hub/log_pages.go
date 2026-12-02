// Copyright (c) 2026 muxd.sh by Bata Labs
// SPDX-License-Identifier: MIT

package hub

import (
	"fmt"
	"html/template"
	"net/http"
	"sort"
	"strings"
	"time"
)

func (h *Hub) handleWebLogs(w http.ResponseWriter, r *http.Request) {
	query := r.URL.Query()
	level, search, filterNode := query.Get("level"), strings.TrimSpace(query.Get("q")), query.Get("node")
	limit := 200

	rows, err := h.db.Query(
		`SELECT l.id, l.node_id, COALESCE(n.name, ''), l.level, l.message, l.created_at
		FROM hub_logs l LEFT JOIN nodes n ON l.node_id = n.id
		WHERE (? = '' OR l.level = ?)
		AND (? = '' OR COALESCE(n.name, '') = ?)
		AND (? = '' OR instr(lower(l.message), lower(?)) > 0)
		ORDER BY l.created_at DESC LIMIT ?`,
		level, level, filterNode, filterNode, search, search, limit,
	)
	if err != nil {
		h.renderPage(w, r, "logs", "Logs", &templateData{})
		return
	}
	defer rows.Close()

	nodeSet := map[string]bool{}
	for _, node := range h.listNodes() {
		nodeSet[node.Name] = true
	}
	var logs []logLine
	for rows.Next() {
		var l logLine
		var id, nodeID, createdAt string
		if err := rows.Scan(&id, &nodeID, &l.NodeName, &l.Level, &l.Message, &createdAt); err != nil {
			continue
		}
		if t, err := time.Parse(time.RFC3339, createdAt); err == nil {
			l.Time = t.UTC().Format("Jan 02 15:04:05")
			l.At = t.UTC().Format(time.RFC3339)
		}
		nodeSet[l.NodeName] = true
		logs = append(logs, l)
	}

	var nodeNames []string
	for n := range nodeSet {
		nodeNames = append(nodeNames, n)
	}
	sort.Strings(nodeNames)

	// HTMX partial: return just log lines, not the full page
	if r.URL.Query().Get("partial") == "1" {
		h.renderLogPartial(w, logs)
		return
	}

	h.renderPage(w, r, "logs", "Logs", &templateData{
		Logs:      logs,
		NodeNames: nodeNames,
	})
}

// renderLogPartial returns just the log lines HTML for HTMX partial updates.
func (h *Hub) renderLogPartial(w http.ResponseWriter, logs []logLine) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	if len(logs) == 0 {
		fmt.Fprint(w, `<li class="empty">No log lines match.</li>`)
		return
	}
	for _, l := range logs {
		fmt.Fprintf(w, `<li class="log-line">
<span class="log-time">%s</span>
<span class="log-level log-level-%s">%s</span>
<span class="log-msg">%s<span class="log-node"> · %s</span></span>
</li>`, template.HTMLEscapeString(l.Time), template.HTMLEscapeString(l.Level),
			template.HTMLEscapeString(l.Level), template.HTMLEscapeString(l.Message), template.HTMLEscapeString(l.NodeName))
	}
}
