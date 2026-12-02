// Copyright (c) 2026 muxd.sh by Bata Labs
// SPDX-License-Identifier: MIT

package hub

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/batalabs/muxd/internal/provider"
)

func (h *Hub) handleWebDashboard(w http.ResponseWriter, r *http.Request) {
	nodes := h.listNodes()
	sessions := h.getAggregatedSessions(r)

	stats := dashboardStats{}
	var nodeCards []nodeCard
	for _, n := range nodes {
		stats.Nodes++
		if n.Status == StatusOnline {
			stats.NodesOnline++
		}
		nodeCards = append(nodeCards, nodeCard{
			ID:       n.ID,
			Name:     n.Name,
			Status:   string(n.Status),
			Platform: n.Platform,
			Arch:     n.Arch,
			Version:  n.Version,
			Provider: n.Provider,
			Model:    n.Model,
			Tools:    len(n.Tools),
			MCP:      len(n.MCPTools),
		})
	}

	workers, _ := h.store.ListWorkers()
	stats.Workers = len(workers)
	for _, agent := range workers {
		if agentActive(agent.Status) {
			stats.WorkersActive++
		}
	}

	var recentSessions []sessionCard
	costByModel := map[string]float64{}
	for _, s := range sessions {
		stats.Sessions++
		cost, _ := s["cost"].(float64)
		stats.Cost += cost
		inTokens, _ := s["input_tokens"].(float64)
		outTokens, _ := s["output_tokens"].(float64)
		stats.Tokens += (inTokens + outTokens) / 1000

		model, _ := s["model"].(string)
		if model != "" {
			costByModel[model] += cost
		}

		if stats.Sessions <= 10 {
			title := strVal(s["title"])
			if title == "" {
				if id := strVal(s["id"]); len(id) > 8 {
					title = id[:8]
				}
			}
			recentSessions = append(recentSessions, sessionCard{
				ID:       strVal(s["id"]),
				Title:    title,
				NodeID:   strVal(s["node_id"]),
				NodeName: strVal(s["node_name"]),
				Provider: strVal(s["provider"]),
				Model:    model,
				Cost:     cost,
				Tokens:   (inTokens + outTokens) / 1000,
				Messages: intVal(s["message_count"]),
				TimeAgo:  timeAgoStr(s["updated_at"]),
			})
		}
	}

	var mc []modelCost
	for m, c := range costByModel {
		mc = append(mc, modelCost{Model: m, Cost: c})
	}
	sort.Slice(mc, func(i, j int) bool { return mc[i].Cost > mc[j].Cost })

	h.renderPage(w, r, "dashboard", "Dashboard", &templateData{
		Stats:          stats,
		Nodes:          nodeCards,
		RecentSessions: recentSessions,
		CostByModel:    mc,
	})
}

// agentActive reports whether an agent's status counts as active on the
// dashboard: switched on ("active", or the older "running") or handling a
// message right now ("working"). The Agents page uses the same rule in
// web/src/workers.tsx.
func agentActive(status string) bool {
	switch status {
	case "active", "running", "working":
		return true
	}
	return false
}

func (h *Hub) handleWebSessions(w http.ResponseWriter, r *http.Request) {
	sessions := h.getAggregatedSessions(r)
	search := r.URL.Query().Get("q")
	filterNode := r.URL.Query().Get("node")
	filterModel := r.URL.Query().Get("model")

	nodeSet := map[string]bool{}
	modelSet := map[string]bool{}
	var cards []sessionCard
	var totalCost float64
	var totalTokens float64

	for _, s := range sessions {
		nodeName := strVal(s["node_name"])
		model := strVal(s["model"])
		nodeSet[nodeName] = true
		modelSet[model] = true

		if filterNode != "" && nodeName != filterNode {
			continue
		}
		if filterModel != "" && model != filterModel {
			continue
		}
		if search != "" {
			q := strings.ToLower(search)
			title := strings.ToLower(strVal(s["title"]))
			id := strings.ToLower(strVal(s["id"]))
			cwd := strings.ToLower(strVal(s["cwd"]) + " " + strVal(s["project_path"]))
			if !strings.Contains(title, q) && !strings.Contains(id, q) && !strings.Contains(cwd, q) {
				continue
			}
		}

		cost, _ := s["cost"].(float64)
		inTokens, _ := s["input_tokens"].(float64)
		outTokens, _ := s["output_tokens"].(float64)
		tokens := (inTokens + outTokens) / 1000
		totalCost += cost
		totalTokens += tokens

		title := strVal(s["title"])
		if title == "" {
			if id := strVal(s["id"]); len(id) > 8 {
				title = id[:8]
			}
		}

		cards = append(cards, sessionCard{
			ID:       strVal(s["id"]),
			Title:    title,
			NodeID:   strVal(s["node_id"]),
			NodeName: nodeName,
			Provider: strVal(s["provider"]),
			Model:    model,
			Cost:     cost,
			Tokens:   tokens,
			Messages: intVal(s["message_count"]),
			TimeAgo:  timeAgoStr(s["updated_at"]),
		})
	}

	sort.Slice(cards, func(i, j int) bool {
		return cards[i].TimeAgo < cards[j].TimeAgo
	})

	var nodeNames, models []string
	for n := range nodeSet {
		nodeNames = append(nodeNames, n)
	}
	for m := range modelSet {
		models = append(models, m)
	}
	sort.Strings(nodeNames)
	sort.Strings(models)

	h.renderPage(w, r, "sessions", "Sessions", &templateData{
		Sessions:    cards,
		Total:       len(cards),
		TotalCost:   totalCost,
		TotalTokens: totalTokens,
		NodeNames:   nodeNames,
		Models:      models,
		SessionList: h.adminSessionList(r.Context(), sessions),
	})
}

func (h *Hub) handleWebMemory(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case http.MethodPost:
		key := r.FormValue("key")
		value := r.FormValue("value")
		if key != "" {
			if _, err := h.db.Exec(`INSERT OR REPLACE INTO memory (key, value, updated_at) VALUES (?, ?, ?)`,
				key, value, time.Now().Format(time.RFC3339)); err != nil {
				writeHubJSON(w, http.StatusInternalServerError, map[string]string{"error": "could not save the memory fact"})
				return
			}
		}
	case http.MethodDelete:
		key := r.FormValue("key")
		if key != "" {
			if _, err := h.db.Exec(`DELETE FROM memory WHERE key = ?`, key); err != nil {
				writeHubJSON(w, http.StatusInternalServerError, map[string]string{"error": "could not delete the memory fact"})
				return
			}
		}
	}

	rows, err := h.db.Query(`SELECT key, value FROM memory ORDER BY key`)
	if err != nil {
		h.renderPage(w, r, "memory", "Memory", &templateData{Facts: []factItem{}})
		return
	}
	defer rows.Close()

	var items []factItem
	for rows.Next() {
		var k, v string
		if rows.Scan(&k, &v) == nil {
			items = append(items, factItem{Key: k, Value: v})
		}
	}

	h.renderPage(w, r, "memory", "Memory", &templateData{
		Facts:     items,
		FactCount: len(items),
	})
}

func (h *Hub) handleWebSettings(w http.ResponseWriter, r *http.Request) {
	data := &templateData{}

	if r.Method == http.MethodPut || r.Method == http.MethodPost {
		saved, err := h.updateChannelSettings(ChannelSettings{
			SlackBotToken: r.FormValue("slack_bot_token"),
			SlackAppToken: r.FormValue("slack_app_token"),
		})
		switch {
		case errors.Is(err, errPrefsNotLoaded):
			// Nothing to save without loaded preferences.
		case err != nil:
			data.Error = err.Error()
		case saved:
			data.Saved = true
			h.logf("hub settings updated via web UI")
		}
	}

	masked := h.maskedChannelSettings()
	data.SlackBotToken, data.SlackAppToken = masked.SlackBotToken, masked.SlackAppToken
	data.Network = h.networkView()

	h.renderPage(w, r, "settings", "Settings", data)
}

// getAggregatedSessions fetches sessions from all online nodes.
func (h *Hub) getAggregatedSessions(r *http.Request) []map[string]any {
	nodes := h.listNodes()
	var results []map[string]any
	var mu sync.Mutex
	var wg sync.WaitGroup

	client := h.workerClient(sessionAggregationTimeout)
	for _, node := range nodes {
		if node.Status != StatusOnline {
			continue
		}
		origin, err := h.workerOrigin(node)
		if err != nil {
			continue
		}
		wg.Add(1)
		go func(node *Node, origin string) {
			defer wg.Done()
			url := origin + "/api/sessions?limit=200"
			req, err := http.NewRequestWithContext(r.Context(), "GET", url, nil)
			if err != nil {
				return
			}
			req.Header.Set("Authorization", "Bearer "+node.Token)
			resp, err := client.Do(req)
			if err != nil {
				h.logf("session aggregation: node %s: %v", node.ID, err)
				return
			}
			body, _ := io.ReadAll(resp.Body)
			resp.Body.Close()
			if resp.StatusCode != http.StatusOK {
				return
			}
			var sessions []map[string]any
			if err := json.Unmarshal(body, &sessions); err != nil {
				return
			}
			mu.Lock()
			for _, s := range sessions {
				s["node_id"] = node.ID
				s["node_name"] = node.Name
				if _, ok := s["cost"]; !ok {
					model, _ := s["model"].(string)
					inputTokens, _ := s["input_tokens"].(float64)
					outputTokens, _ := s["output_tokens"].(float64)
					s["cost"] = provider.ModelCost(model, int(inputTokens), int(outputTokens))
				}
				if _, ok := s["provider"]; !ok {
					s["provider"] = node.Provider
				}
				results = append(results, s)
			}
			mu.Unlock()
		}(node, origin)
	}
	wg.Wait()
	return results
}
