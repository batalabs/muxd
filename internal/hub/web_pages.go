// Copyright (c) 2026 muxd.sh by Bata Labs
// SPDX-License-Identifier: MIT

package hub

import (
	"embed"
	"encoding/json"
	"fmt"
	"html/template"
	"io/fs"
	"log"
	"net/http"
	"time"
)

//go:embed templates
var templateFS embed.FS

//go:embed static
var staticFS embed.FS

type templateData struct {
	Title       string
	Page        string
	Version     string
	ReactData   string
	AccountMode bool
	MemberMode  bool
	LocalMode   bool
	// PasswordMode marks a shared Hub with built-in accounts (Change password link).
	PasswordMode bool
	Placement    *accountPlacementPage
	// SessionList and SessionPage are the React data of the Sessions page
	// and of one session's page.
	SessionList  *adminSessionsPage
	SessionPage  *sessionPageData
	LocalModel   *localModelView
	HostedModels *hostedModelView
	// Access is the page data of an Access page (worker access, members,
	// devices, password), built by its handler with Page and Version set.
	Access any

	// Shared
	Error string
	Saved bool

	// Settings: how a shared Hub is reached (owner and admins only)
	Network *networkView

	// Dashboard
	Stats          dashboardStats
	Nodes          []nodeCard
	RecentSessions []sessionCard
	CostByModel    []modelCost

	// Sessions
	Sessions    []sessionCard
	Total       int
	TotalCost   float64
	TotalTokens float64
	NodeNames   []string
	Models      []string

	// Logs
	Logs []logLine

	// Memory
	Facts     []factItem
	FactCount int

	// Workers
	Workers     []workerCard
	WorkerNodes []nodeCard // for worker create form node selector

	// Worker detail
	Worker   workerDetailCard
	Activity []activityItem

	// Node detail
	Node             nodeDetailCard
	Sessions2        []sessionCard
	NodeConfigurable bool // the config page is offered (built-in local Hub only)

	// Node config (proxied from daemon)
	NodeID     string
	NodeName   string
	NodeConfig map[string]any

	// Settings: masked Hub-wide tokens. Agent detail: "saved" or "not set".
	SlackBotToken string
	SlackAppToken string

	// Worker detail channel config
	SlackChannel  string
	WebhookSecret string // "saved" or "not set"

	// Worker detail guardrails
	WorkerTools     string
	WorkerMaxTokens int
	WorkerMaxCost   float64
	WorkerMaxIters  int
	WorkerRepos     string

	// Worker edit form (pre-populated values)
	EditWorker       bool
	EditSlackChannel string
	EditAllowedTools string
	EditMaxTokens    int
	EditMaxCost      float64
	EditMaxIters     int
	EditAllowedRepos string
	EditNodeID       string
}

type dashboardStats struct {
	Nodes         int
	NodesOnline   int
	Workers       int
	WorkersActive int
	Sessions      int
	Cost          float64
	Tokens        float64
}

type nodeCard struct {
	ID       string
	Name     string
	Status   string
	Platform string
	Arch     string
	Version  string
	Provider string
	Model    string
	Tools    int
	MCP      int
}

type sessionCard struct {
	ID       string
	Title    string
	NodeID   string
	NodeName string
	Provider string
	Model    string
	Cost     float64
	Tokens   float64
	Messages int
	TimeAgo  string
}

type modelCost struct {
	Model string
	Cost  float64
}

type logLine struct {
	Level    string
	Message  string
	NodeName string
	Time     string
	At       string
}

type factItem struct {
	Key   string
	Value string
}

type workerCard struct {
	ID         string
	Name       string
	Role       string
	Status     string
	Channels   string
	ReviewMode string
	ToolCount  int
	NodeName   string
}

type workerDetailCard struct {
	ID         string
	Name       string
	Role       string
	Status     string
	Channels   string
	ReviewMode string
	Persona    string
	CreatedAt  string
	NodeName   string
	NodeID     string
}

type activityItem struct {
	Summary string
	Status  string
	TimeAgo string
}

type nodeDetailCard struct {
	ID       string
	Name     string
	Status   string
	Platform string
	Arch     string
	Version  string
	Provider string
	Model    string
	Tools    int
	MCP      int
	LastSeen string
}

func (h *Hub) renderPage(w http.ResponseWriter, r *http.Request, page, title string, data *templateData) {
	data.Title = title
	data.Page = page
	data.Version = h.version
	data.AccountMode = h.accounts != nil
	data.PasswordMode = h.accounts != nil && h.accounts.password != nil
	data.LocalMode = h.stopLocal != nil && h.localDashboardRequest(r)
	w.Header().Set("Cache-Control", "no-store")
	payload := reactPagePayload(data)
	if payload != nil && page != "login" {
		w.Header().Add("Vary", "Accept")
		if r.Header.Get("Accept") == "application/json" {
			writeHubJSON(w, http.StatusOK, payload)
			return
		}
	}

	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Content-Security-Policy", dashboardCSP())

	// Clone the base template and parse only this page's content block.
	// This avoids the "last content wins" problem.
	pageFile := "templates/" + page + ".html"
	pageData, err := templateFS.ReadFile(pageFile)
	if err != nil {
		pageData, _ = templateFS.ReadFile("templates/not_found.html")
	}

	// Create a fresh template: parse the page's content block, then the layout.
	t, err := template.New("render").Parse(string(pageData))
	if err != nil {
		log.Printf("template parse error for %s: %v", page, err)
		http.Error(w, "template error", http.StatusInternalServerError)
		return
	}
	// Also parse the layout (which uses {{template "content" .}})
	layoutData, _ := templateFS.ReadFile("templates/layout.html")
	t, err = t.Parse(string(layoutData))
	if err != nil {
		log.Printf("layout parse error: %v", err)
		http.Error(w, "template error", http.StatusInternalServerError)
		return
	}
	// HTMX requests get just the content block, not the full layout
	if r.Header.Get("HX-Request") == "true" {
		if err := t.ExecuteTemplate(w, "content", data); err != nil {
			log.Printf("template execute error: %v", err)
		}
		return
	}
	if _, err := fs.Stat(staticFS, "static/react/app.js"); err == nil {
		data.ReactData = reactPageData(payload)
	}
	if err := t.ExecuteTemplate(w, "layout", data); err != nil {
		log.Printf("template execute error: %v", err)
	}
}

// Helper functions

func strVal(v any) string {
	if v == nil {
		return ""
	}
	if s, ok := v.(string); ok {
		return s
	}
	return fmt.Sprintf("%v", v)
}

func intVal(v any) int {
	switch n := v.(type) {
	case float64:
		return int(n)
	case int:
		return n
	case json.Number:
		i, _ := n.Int64()
		return int(i)
	}
	return 0
}

func timeAgoStr(v any) string {
	s, ok := v.(string)
	if !ok || s == "" {
		return ""
	}
	t, err := time.Parse(time.RFC3339, s)
	if err != nil {
		return ""
	}
	seconds := int(time.Since(t).Seconds())
	if seconds < 0 {
		seconds = 0
	}
	if seconds < 60 {
		return fmt.Sprintf("%ds ago", seconds)
	}
	if seconds < 3600 {
		return fmt.Sprintf("%dm ago", seconds/60)
	}
	if seconds < 86400 {
		return fmt.Sprintf("%dh ago", seconds/3600)
	}
	return fmt.Sprintf("%dd ago", seconds/86400)
}
