// Copyright (c) 2026 muxd.sh by Bata Labs
// SPDX-License-Identifier: MIT

package hub

import "encoding/json"

// Keep browser bootstrap data separate from templateData, which also carries
// credentials and settings for the existing server-rendered routes.
type reactDashboard struct {
	Page           string
	Version        string
	Stats          dashboardStats
	RecentSessions []sessionCard
	Nodes          []nodeCard
	CostByModel    []modelCost
}

func reactDashboardData(data *templateData) reactDashboard {
	return reactDashboard{
		Page:           "dashboard",
		Version:        data.Version,
		Stats:          data.Stats,
		RecentSessions: data.RecentSessions,
		Nodes:          data.Nodes,
		CostByModel:    data.CostByModel,
	}
}

func reactPagePayload(data *templateData) any {
	switch data.Page {
	case "account_sessions":
		return data.Placement
	case "local_models":
		if data.LocalModel == nil {
			return nil
		}
		view := *data.LocalModel
		view.Page, view.Version = data.Page, data.Version
		return view
	case "hosted_models":
		if data.HostedModels == nil {
			return nil
		}
		view := *data.HostedModels
		view.Page, view.Version = data.Page, data.Version
		return view
	case "worker_access", "members", "devices", "change_password":
		return data.Access
	case "dashboard":
		return reactDashboardData(data)
	case "login":
		return struct {
			Page  string
			Error string
		}{Page: "login", Error: data.Error}
	case "sessions":
		if data.SessionList == nil {
			return nil
		}
		return data.SessionList
	case "session":
		if data.SessionPage == nil {
			return nil
		}
		return data.SessionPage
	case "nodes":
		return struct {
			Page, Version string
			Nodes         []nodeCard
		}{data.Page, data.Version, data.Nodes}
	case "node_detail":
		return struct {
			Page, Version string
			Node          nodeDetailCard
			Sessions      []sessionCard
			Configurable  bool
		}{data.Page, data.Version, data.Node, data.Sessions2, data.NodeConfigurable}
	case "node_config":
		values := make(map[string]string)
		for _, field := range []string{"model", "daemon_bind_address", "ollama_url"} {
			values[field], _ = data.NodeConfig[field].(string)
		}
		configured := make(map[string]bool)
		for _, field := range []string{"zai_api_key", "fireworks_api_key", "anthropic_api_key", "openai_api_key", "google_api_key", "grok_api_key", "mistral_api_key", "deepinfra_api_key", "brave_api_key", "textbelt_api_key"} {
			value, _ := data.NodeConfig[field].(string)
			configured[field] = value != ""
		}
		return struct {
			Page, Version, Error string
			NodeID, NodeName     string
			Values               map[string]string
			Configured           map[string]bool
			Saved                bool
		}{data.Page, data.Version, data.Error, data.NodeID, data.NodeName, values, configured, data.Saved}
	case "logs":
		return struct {
			Page, Version string
			Logs          []logLine
			NodeNames     []string
		}{data.Page, data.Version, data.Logs, data.NodeNames}
	case "memory":
		return struct {
			Page, Version string
			Facts         []factItem
			FactCount     int
		}{data.Page, data.Version, data.Facts, data.FactCount}
	case "workers":
		return struct {
			Page, Version, Error string
			Workers              []workerCard
			WorkerNodes          []nodeCard
		}{data.Page, data.Version, data.Error, data.Workers, data.WorkerNodes}
	case "worker_detail":
		return struct {
			Page, Version, Error string
			Worker               workerDetailCard
			WorkerNodes          []nodeCard
			Activity             []activityItem
			AllowedTools         string
			AllowedRepos         string
			MaxTokens            int
			MaxIters             int
			MaxCost              float64
			SlackChannel         string
			SlackBotToken        string // "saved" or "not set", never the token
			SlackAppToken        string
			WebhookSecret        string
		}{
			data.Page, data.Version, data.Error, data.Worker, data.WorkerNodes, data.Activity,
			data.EditAllowedTools, data.EditAllowedRepos, data.EditMaxTokens, data.EditMaxIters, data.EditMaxCost,
			data.EditSlackChannel, data.SlackBotToken, data.SlackAppToken, data.WebhookSecret,
		}
	case "settings":
		return struct {
			Page, Version string
			Network       *networkView
		}{data.Page, data.Version, data.Network}
	}
	return nil
}

func reactPageData(payload any) string {
	if payload == nil {
		return ""
	}
	encoded, err := json.Marshal(payload)
	if err != nil {
		return ""
	}
	return string(encoded)
}
