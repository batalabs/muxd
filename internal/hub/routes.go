// Copyright (c) 2026 muxd.sh by Bata Labs
// SPDX-License-Identifier: MIT

package hub

import (
	"context"
	"fmt"
	"io/fs"
	"net/http"
	"os"
	"time"
)

const sessionAggregationTimeout = 5 * time.Second

func (h *Hub) registerRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/health", h.handleHealth)
	if h.accounts != nil {
		mux.HandleFunc("GET /api/account/nodes", h.withAccountCLI(h.accountListWorkers))
		mux.HandleFunc("GET /api/account/nodes/{nodeID}/models", h.withAccountCLI(h.accountListWorkerModels))
		mux.HandleFunc("GET /api/account/nodes/{nodeID}/api/sessions", h.withAccountCLI(h.accountListSessions))
		mux.HandleFunc("POST /api/account/nodes/{nodeID}/api/sessions", h.withAccountCLI(h.accountCreateSession))
		mux.HandleFunc("GET /api/account/nodes/{nodeID}/api/sessions/{id}", h.withAccountCLI(h.accountSessionRequest))
		mux.HandleFunc("DELETE /api/account/nodes/{nodeID}/api/sessions/{id}", h.withAccountCLI(h.accountSessionRequest))
		mux.HandleFunc("GET /api/account/nodes/{nodeID}/api/sessions/{id}/{action...}", h.withAccountCLI(h.accountSessionRequest))
		mux.HandleFunc("POST /api/account/nodes/{nodeID}/api/sessions/{id}/{action...}", h.withAccountCLI(h.accountSessionRequest))
		mux.HandleFunc("GET /access/workers", h.withWebAuth(h.workerAccess))
		mux.HandleFunc("POST /access/workers/invite", h.withWebAuth(h.createWorkerInvitation))
		mux.HandleFunc("POST /access/workers/invites/{id}/revoke", h.withWebAuth(h.revokeWorkerCode))
		mux.HandleFunc("POST /access/workers/{id}/revoke", h.withWebAuth(h.revokeWorkerAccess))
		mux.HandleFunc("POST /access/workers/{id}/grant", h.withWebAuth(h.grantMemberWorker))
		mux.HandleFunc("POST /access/workers/{id}/grants/{memberID}/revoke", h.withWebAuth(h.revokeMemberWorker))
		mux.HandleFunc("GET /access/devices", h.withAccountBrowser(h.accountDevices))
		mux.HandleFunc("GET /access/sessions", h.withAccountBrowser(h.accountSessionsPage))
		mux.HandleFunc("POST /access/sessions", h.withAccountBrowser(h.startAccountBrowserSession))
		mux.HandleFunc("GET /access/sessions/{workerID}/{sessionID}", h.withAccountBrowser(h.accountSessionDetailPage))
		mux.HandleFunc("GET /access/sessions/{workerID}/{sessionID}/messages", h.withAccountBrowser(h.accountSessionMessages))
		mux.HandleFunc("GET /access/sessions/{workerID}/{sessionID}/events", h.withAccountBrowser(h.accountSessionEvents))
		mux.HandleFunc("GET /access/sessions/{workerID}/{sessionID}/view", h.withAccountBrowser(h.accountSessionView))
		mux.HandleFunc("POST /access/sessions/{workerID}/{sessionID}/rename", h.withAccountBrowser(h.accountSessionRename))
		mux.HandleFunc("POST /access/sessions/{workerID}/{sessionID}/delete", h.withAccountBrowser(h.accountSessionDelete))
		mux.HandleFunc("POST /access/devices/{id}/revoke", h.withAccountBrowser(h.revokeAccountDevice))
		mux.HandleFunc("GET /access/members", h.withAdministrator(h.accountMembers))
		mux.HandleFunc("POST /access/members/{id}/revoke", h.withAdministrator(h.revokeAccountMember))
		mux.HandleFunc("POST /access/members/{id}/restore", h.withAdministrator(h.restoreAccountMember))
		mux.HandleFunc("POST /access/members/{id}/admin", h.withAdministrator(h.promoteMember))
		mux.HandleFunc("POST /access/members/{id}/member", h.withAdministrator(h.demoteMember))
		mux.HandleFunc("GET /access/models", h.withWebAuth(h.hostedModelsPage))
		mux.HandleFunc("POST /access/models", h.withWebAuth(h.createHostedModel))
		mux.HandleFunc("POST /access/models/{id}/credential", h.withWebAuth(h.updateHostedModelCredential))
		mux.HandleFunc("POST /access/models/{id}/delete", h.withWebAuth(h.deleteHostedModel))
		mux.HandleFunc("POST /auth/workers/enroll", h.redeemWorkerInvitation)
		mux.HandleFunc("GET /network/ca.pem", h.serveHubCA)
		mux.HandleFunc("POST /settings/network", h.withWebAuth(h.saveNetworkSettings))
		mux.HandleFunc("POST /settings/network/renew", h.withWebAuth(h.renewNetworkCertificate))
		h.registerWorkerRoutes(mux)
		if h.accounts.password != nil {
			h.registerPasswordRoutes(mux)
		}
	}
	mux.HandleFunc("POST /api/local/dashboard", h.issueDashboardTicket)
	mux.HandleFunc("POST /api/local/stop", h.handleLocalStop)
	mux.HandleFunc("GET /local/dashboard", h.consumeDashboardTicket)
	mux.HandleFunc("GET /local/models", h.withWebAuth(h.localModelsPage))
	mux.HandleFunc("POST /local/models", h.withWebAuth(h.saveLocalModel))
	mux.HandleFunc("POST /local/models/{id}/default", h.withWebAuth(h.setDefaultLocalModel))
	mux.HandleFunc("POST /local/models/{id}/delete", h.withWebAuth(h.removeLocalModel))
	mux.HandleFunc("POST /api/hub/nodes/register", h.withAuth(h.handleRegisterNode))
	mux.HandleFunc("GET /api/hub/nodes", h.withAuth(h.handleListNodes))
	mux.HandleFunc("GET /api/hub/nodes/{id}", h.withAuth(h.handleGetNode))
	mux.HandleFunc("POST /api/hub/nodes/{id}/heartbeat", h.withAuth(h.handleHeartbeat))
	mux.HandleFunc("POST /api/hub/nodes/{id}/offline", h.withAuth(h.handleNodeOffline))
	mux.HandleFunc("GET /api/hub/sessions", h.withAuth(h.handleAggregatedSessions))
	mux.HandleFunc("POST /api/hub/logs", h.withAuth(h.handleIngestLog))
	mux.HandleFunc("GET /api/hub/logs", h.withAuth(h.handleListLogs))
	mux.HandleFunc("GET /api/hub/logs/stream", h.withAuth(h.handleLogStream))
	mux.HandleFunc("GET /api/hub/memory", h.withAuth(h.handleGetMemory))
	mux.HandleFunc("PUT /api/hub/memory", h.withAuth(h.handlePutMemory))
	// Settings
	mux.HandleFunc("GET /api/hub/settings", h.withAuth(h.handleGetSettings))
	mux.HandleFunc("PUT /api/hub/settings", h.withAuth(h.handleUpdateSettings))
	// Proxy routes - supports all HTTP methods for forwarding to daemon nodes
	mux.HandleFunc("GET /api/hub/proxy/{nodeID}/{path...}", h.withAuth(h.handleProxy))
	mux.HandleFunc("POST /api/hub/proxy/{nodeID}/{path...}", h.withAuth(h.handleProxy))
	mux.HandleFunc("PUT /api/hub/proxy/{nodeID}/{path...}", h.withAuth(h.handleProxy))
	mux.HandleFunc("DELETE /api/hub/proxy/{nodeID}/{path...}", h.withAuth(h.handleProxy))

	// Worker routes
	if h.store != nil {
		mux.HandleFunc("POST /api/workers", h.withAuth(h.handleCreateWorker))
		mux.HandleFunc("GET /api/workers", h.withAuth(h.handleListWorkers))
		mux.HandleFunc("GET /api/workers/{id}", h.withAuth(h.handleGetWorker))
		mux.HandleFunc("PUT /api/workers/{id}", h.withAuth(h.handleUpdateWorker))
		mux.HandleFunc("DELETE /api/workers/{id}", h.withAuth(h.handleDeleteWorker))
		mux.HandleFunc("GET /api/workers/{id}/activity", h.withAuth(h.handleListWorkerActivity))
		mux.HandleFunc("POST /api/workers/{id}/activity/{activityId}/approve", h.withAuth(h.handleApproveActivity))
		mux.HandleFunc("POST /api/workers/{id}/activity/{activityId}/reject", h.withAuth(h.handleRejectActivity))
		// Webhook routes (no auth — verified via HMAC)
		mux.HandleFunc("POST /api/webhooks/github", h.handleGitHubWebhook)
	}

	// HTMX web UI routes (server-rendered templates)
	mux.HandleFunc("GET /login", h.handleWebLogin)
	mux.HandleFunc("GET "+oidcCallbackPath, h.finishBrowserSignIn)
	mux.HandleFunc("POST /auth/device/begin", h.beginCLISignIn)
	mux.HandleFunc("POST /auth/device/poll", h.pollCLISignIn)
	mux.HandleFunc("POST /auth/device/logout", h.endCLISignIn)
	mux.HandleFunc("POST /auth/device/status", h.checkCLISignIn)
	mux.HandleFunc("GET /auth/device", h.browserDeviceApproval)
	mux.HandleFunc("POST /auth/device", h.browserDeviceApproval)
	mux.HandleFunc("POST /auth/device/approve", h.browserDeviceApproval)
	mux.HandleFunc("POST /login", h.handleWebLogin)
	mux.HandleFunc("POST /logout", h.handleWebLogout)
	mux.HandleFunc("GET /", h.webAccountHome)
	mux.HandleFunc("GET /sessions", h.withWebAuth(h.handleWebSessions))
	mux.HandleFunc("GET /sessions/{workerID}/{sessionID}", h.withWebAuth(h.adminSessionPage))
	mux.HandleFunc("GET /sessions/{workerID}/{sessionID}/detail", h.withWebAuth(h.adminSessionDetail))
	mux.HandleFunc("GET /sessions/{workerID}/{sessionID}/messages", h.withWebAuth(h.adminSessionMessages))
	mux.HandleFunc("GET /sessions/{workerID}/{sessionID}/events", h.withWebAuth(h.adminSessionEvents))
	mux.HandleFunc("POST /sessions/{workerID}/{sessionID}/rename", h.withWebAuth(h.adminSessionRename))
	mux.HandleFunc("POST /sessions/{workerID}/{sessionID}/delete", h.withWebAuth(h.adminSessionDelete))
	mux.HandleFunc("GET /nodes", h.withWebAuth(h.handleWebNodes))
	mux.HandleFunc("GET /nodes/{id}", h.withWebAuth(h.handleWebNodeDetail))
	mux.HandleFunc("GET /api/hub/nodes/{id}/system", h.withWebAuth(h.handleNodeSystem))
	mux.HandleFunc("GET /nodes/{id}/config", h.withWebAuth(h.handleWebNodeConfig))
	mux.HandleFunc("POST /nodes/{id}/config", h.withWebAuth(h.handleWebNodeConfigSave))
	mux.HandleFunc("DELETE /nodes/{id}", h.withWebAuth(h.handleWebNodeDelete))
	mux.HandleFunc("POST /nodes/{id}/rename", h.withWebAuth(h.handleWebNodeRename))
	mux.HandleFunc("GET /workers", h.withWebAuth(h.handleWebWorkers))
	mux.HandleFunc("POST /workers", h.withWebAuth(h.handleWebWorkerCreate))
	mux.HandleFunc("GET /workers/{id}", h.withWebAuth(h.handleWebWorkerDetail))
	mux.HandleFunc("DELETE /workers/{id}", h.withWebAuth(h.handleWebWorkerDelete))
	mux.HandleFunc("POST /workers/{id}/edit", h.withWebAuth(h.handleWebWorkerUpdate))
	mux.HandleFunc("GET /logs", h.withWebAuth(h.handleWebLogs))
	mux.HandleFunc("GET /logs/live", h.withWebAuth(h.handleLogStream))
	mux.HandleFunc("GET /memory", h.withWebAuth(h.handleWebMemory))
	mux.HandleFunc("POST /memory", h.withWebAuth(h.handleWebMemory))
	mux.HandleFunc("DELETE /memory", h.withWebAuth(h.handleWebMemory))
	mux.HandleFunc("GET /settings", h.withWebAuth(h.handleWebSettings))
	mux.HandleFunc("POST /settings", h.withWebAuth(h.handleWebSettings))
	mux.HandleFunc("PUT /settings", h.withWebAuth(h.handleWebSettings))

	// Static files (embedded)
	staticSub, _ := fs.Sub(staticFS, "static")
	mux.Handle("GET /static/", http.StripPrefix("/static/", http.FileServer(http.FS(staticSub))))
}

// registerWorkerRoutes adds the routes enrolled workers call with their own
// credential. The same-machine worker's loopback listener serves only these.
func (h *Hub) registerWorkerRoutes(mux *http.ServeMux) {
	mux.HandleFunc("POST /api/worker/register", h.registerEnrolledWorker)
	mux.HandleFunc("POST /api/worker/{id}/heartbeat", h.enrolledWorkerHeartbeat)
	mux.HandleFunc("POST /api/worker/{id}/offline", h.enrolledWorkerOffline)
	mux.HandleFunc("POST /api/worker/{id}/logs", h.enrolledWorkerLog)
	mux.HandleFunc("POST /api/worker/{id}/certificate", h.renewWorkerCertificate)
	mux.HandleFunc("POST /api/worker/{id}/inference", h.streamHostedInference)
	mux.HandleFunc("POST /api/worker/{id}/inference/close", h.closeHostedInference)
	mux.HandleFunc("GET /api/worker/peers", h.workerPeers)
	mux.HandleFunc("POST /api/worker/dispatch", h.workerDispatch)
}

// ---------------------------------------------------------------------------
// Health
// ---------------------------------------------------------------------------

func (h *Hub) handleHealth(w http.ResponseWriter, _ *http.Request) {
	v := h.version
	if v == "" {
		v = "dev"
	}
	writeHubJSON(w, http.StatusOK, map[string]any{
		"status":  "ok",
		"mode":    "hub",
		"pid":     os.Getpid(),
		"port":    h.port,
		"version": v,
	})
}

// ---------------------------------------------------------------------------
// Session aggregation
// ---------------------------------------------------------------------------

func (h *Hub) handleAggregatedSessions(w http.ResponseWriter, r *http.Request) {
	results := h.getAggregatedSessions(r)
	if results == nil {
		results = []map[string]any{}
	}
	writeHubJSON(w, http.StatusOK, results)
}

// ---------------------------------------------------------------------------
// Shared memory
// ---------------------------------------------------------------------------

func (h *Hub) handleGetMemory(w http.ResponseWriter, _ *http.Request) {
	rows, err := h.db.Query(`SELECT key, value FROM memory ORDER BY key`)
	if err != nil {
		writeHubJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}
	defer rows.Close()

	facts := make(map[string]string)
	for rows.Next() {
		var k, v string
		if err := rows.Scan(&k, &v); err != nil {
			continue
		}
		facts[k] = v
	}
	writeHubJSON(w, http.StatusOK, facts)
}

func (h *Hub) handlePutMemory(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Facts map[string]string `json:"facts"`
	}
	if !decodeHubJSON(w, r, maxHubBulkJSON, &req) {
		return
	}
	if len(req.Facts) == 0 {
		writeHubJSON(w, http.StatusBadRequest, map[string]string{"error": "facts is required"})
		return
	}
	if err := h.putMemoryFacts(r.Context(), req.Facts); err != nil {
		h.logf("updating shared memory: %v", err)
		writeHubJSON(w, http.StatusInternalServerError, map[string]string{"error": "could not update shared memory"})
		return
	}
	writeHubJSON(w, http.StatusOK, map[string]string{"status": "ok"})
}

// putMemoryFacts applies all facts in one transaction. An empty value deletes the key.
func (h *Hub) putMemoryFacts(ctx context.Context, facts map[string]string) error {
	tx, err := h.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("beginning memory update: %w", err)
	}
	defer tx.Rollback()
	for k, v := range facts {
		if v == "" {
			_, err = tx.ExecContext(ctx, `DELETE FROM memory WHERE key = ?`, k)
		} else {
			_, err = tx.ExecContext(ctx, `INSERT INTO memory (key, value, updated_at) VALUES (?, ?, datetime('now'))
				ON CONFLICT(key) DO UPDATE SET value = excluded.value, updated_at = excluded.updated_at`, k, v)
		}
		if err != nil {
			return fmt.Errorf("updating memory fact %q: %w", k, err)
		}
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("committing memory update: %w", err)
	}
	return nil
}
