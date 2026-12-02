// Copyright (c) 2026 muxd.sh by Bata Labs
// SPDX-License-Identifier: MIT

package hub

import (
	"encoding/json"
	"net/http"
	"strconv"
	"strings"
)

// splitFormList splits a comma-separated form value, dropping blank entries.
func splitFormList(value string) []string {
	var items []string
	for _, item := range strings.Split(value, ",") {
		if item = strings.TrimSpace(item); item != "" {
			items = append(items, item)
		}
	}
	return items
}

// formListJSON encodes a comma-separated form value as a JSON array; an empty
// value encodes as null.
func formListJSON(value string) string {
	data, _ := json.Marshal(splitFormList(value))
	return string(data)
}

// workerScopeJSON builds an agent's hard limits from the agent form.
func workerScopeJSON(r *http.Request) string {
	maxTokens, _ := strconv.Atoi(r.FormValue("max_tokens"))
	maxCost, _ := strconv.ParseFloat(r.FormValue("max_cost"), 64)
	maxIters, _ := strconv.Atoi(r.FormValue("max_iters"))

	scope := map[string]any{}
	if repos := splitFormList(r.FormValue("allowed_repos")); len(repos) > 0 {
		scope["repos"] = repos
	}
	if maxTokens > 0 {
		scope["max_tokens_per_turn"] = maxTokens
	}
	if maxCost > 0 {
		scope["max_cost_per_day"] = maxCost
	}
	if maxIters > 0 {
		scope["max_iterations"] = maxIters
	}
	data, _ := json.Marshal(scope)
	return string(data)
}

// workerFormChannelConfig builds the channel config the agent form submits.
// The form edits only Slack; settings for other channels in previous stay.
// Token fields left blank keep the saved tokens (see saveAgentChannelConfig).
func workerFormChannelConfig(r *http.Request, previous string) string {
	cfg, err := parseChannelConfig(previous)
	if err != nil {
		cfg = channelConfig{}
	}
	slack := map[string]json.RawMessage{}
	for field, key := range map[string]string{
		"slack_channel":   "channel",
		"slack_bot_token": slackBotToken.key,
		"slack_app_token": slackAppToken.key,
	} {
		if value := strings.TrimSpace(r.FormValue(field)); value != "" {
			slack[key], _ = json.Marshal(value)
		}
	}
	cfg["slack"] = slack
	return cfg.encode()
}

// workerListData builds the Agents list page: every agent, plus the online
// workers an agent can be pinned to.
func (h *Hub) workerListData() *templateData {
	workers, _ := h.store.ListWorkers()
	nodeLookup := map[string]string{}
	var nodeCards []nodeCard
	for _, n := range h.listNodes() {
		nodeLookup[n.ID] = n.Name
		if n.Status == StatusOnline {
			nodeCards = append(nodeCards, nodeCard{ID: n.ID, Name: n.Name, Status: string(n.Status), Platform: n.Platform})
		}
	}
	var cards []workerCard
	for _, wk := range workers {
		var channels []string
		_ = json.Unmarshal([]byte(wk.Channels), &channels)
		var toolScope []string
		_ = json.Unmarshal([]byte(wk.ToolScope), &toolScope)
		cards = append(cards, workerCard{
			ID: wk.ID, Name: wk.Name, Role: wk.Role, Status: wk.Status,
			Channels: strings.Join(channels, ", "), ReviewMode: wk.ReviewMode,
			ToolCount: len(toolScope), NodeName: nodeLookup[wk.NodeID],
		})
	}
	return &templateData{Workers: cards, WorkerNodes: nodeCards}
}
