// Copyright (c) 2026 muxd.sh by Bata Labs
// SPDX-License-Identifier: MIT

package hub

import (
	"context"
	"database/sql"
	"errors"
	"net/http"
	"sort"
	"time"
)

// adminSessionsPage is the React data of the Hub's Sessions page: every
// session the online workers report, with the member who started it when
// the Hub has a record of it, and the recorded sessions of offline workers.
type adminSessionsPage struct {
	Page, Version string
	Workers       []placementWorker
	Sessions      []accountSessionRow
	Totals        sessionTotals
}

// sessionTotals sums the counts of the sessions whose worker reported them.
// Rows without counts, such as the recorded sessions of offline workers, are
// left out and counted in Uncounted, so the page can say the sums are partial.
type sessionTotals struct {
	Cost      float64
	Tokens    int
	Uncounted int
}

func totalSessions(rows []accountSessionRow) sessionTotals {
	var t sessionTotals
	for _, row := range rows {
		if !row.Stats {
			t.Uncounted++
			continue
		}
		t.Cost += row.Cost
		t.Tokens += row.InputTokens + row.OutputTokens
	}
	return t
}

// adminSessionList builds the Sessions page data from the workers' reports.
func (h *Hub) adminSessionList(ctx context.Context, reported []map[string]any) *adminSessionsPage {
	models := h.adminSessionModels(ctx)
	members := h.hubSessionMembers(ctx)
	page := &adminSessionsPage{Page: "sessions", Version: h.version, Workers: []placementWorker{}, Sessions: make([]accountSessionRow, 0, len(reported))}
	for _, node := range h.listNodes() {
		page.Workers = append(page.Workers, placementWorker{node.ID, node.Name, node.Workspace, node.Status == StatusOnline})
	}
	sort.Slice(page.Workers, func(i, j int) bool { return page.Workers[i].Name < page.Workers[j].Name })
	for _, s := range reported {
		row := accountSessionRow{
			ID: strVal(s["id"]), WorkerID: strVal(s["node_id"]), WorkerName: strVal(s["node_name"]), WorkerOnline: true,
			Workspace: strVal(s["project_path"]), Model: strVal(s["model"]), Title: strVal(s["title"]),
			Stats: true, InputTokens: intVal(s["input_tokens"]), OutputTokens: intVal(s["output_tokens"]), MessageCount: intVal(s["message_count"]),
			CreatedAt: reportedTime(s["created_at"]), UpdatedAt: reportedTime(s["updated_at"]),
		}
		row.ModelLabel = models.label(row.Model)
		row.Cost = models.cost(row.Model, row.InputTokens, row.OutputTokens)
		row.Member = members[row.WorkerID+"/"+row.ID]
		page.Sessions = append(page.Sessions, row)
	}
	page.Sessions = append(page.Sessions, h.offlineRecordedSessions(ctx, models)...)
	sort.SliceStable(page.Sessions, func(i, j int) bool { return page.Sessions[i].UpdatedAt.After(page.Sessions[j].UpdatedAt) })
	page.Totals = totalSessions(page.Sessions)
	return page
}

// offlineRecordedSessions lists the sessions the Hub has a record of on
// workers that are offline, so the Sessions page still reaches them. Their
// counts are unknown until the worker is back.
func (h *Hub) offlineRecordedSessions(ctx context.Context, models sessionModels) []accountSessionRow {
	if h.accounts == nil {
		return nil
	}
	rows, err := h.db.QueryContext(ctx, `SELECT s.worker_id, s.id, s.workspace, s.model, s.title, s.created_at, s.updated_at, m.subject
 FROM hub_auth_sessions s JOIN hub_auth_members m ON m.id = s.member_id`)
	if err != nil {
		h.logf("offline sessions: %v", err)
		return nil
	}
	defer rows.Close()
	var out []accountSessionRow
	for rows.Next() {
		var row accountSessionRow
		var created, updated int64
		if err := rows.Scan(&row.WorkerID, &row.ID, &row.Workspace, &row.Model, &row.Title, &created, &updated, &row.Member); err != nil {
			h.logf("offline sessions: %v", err)
			return out
		}
		node := h.getNode(row.WorkerID)
		if node == nil || node.Status == StatusOnline {
			continue
		}
		row.WorkerName = node.Name
		row.ModelLabel = models.label(row.Model)
		row.CreatedAt, row.UpdatedAt = time.UnixMilli(created).UTC(), time.UnixMilli(updated).UTC()
		out = append(out, row)
	}
	if err := rows.Err(); err != nil {
		h.logf("offline sessions: %v", err)
	}
	return out
}

func reportedTime(v any) time.Time {
	t, err := time.Parse(time.RFC3339Nano, strVal(v))
	if err != nil {
		return time.Time{}
	}
	return t.UTC()
}

// adminSessionModels is sessionModels for the admin pages, which also run
// on a Hub without hosted models: labels then stay the model ids.
func (h *Hub) adminSessionModels(ctx context.Context) sessionModels {
	if h.accounts == nil {
		return sessionModels{}
	}
	models, err := h.sessionModels(ctx)
	if err != nil {
		h.logf("session models: %v", err)
		return sessionModels{}
	}
	return models
}

// hubSessionMembers maps "workerID/sessionID" to the name of the member
// whose session it is, for every session the Hub has a record of. A Hub
// without accounts has none.
func (h *Hub) hubSessionMembers(ctx context.Context) map[string]string {
	members := map[string]string{}
	if h.accounts == nil {
		return members
	}
	rows, err := h.db.QueryContext(ctx, `SELECT s.worker_id, s.id, m.subject FROM hub_auth_sessions s
 JOIN hub_auth_members m ON m.id = s.member_id`)
	if err != nil {
		h.logf("session members: %v", err)
		return members
	}
	defer rows.Close()
	for rows.Next() {
		var worker, id, subject string
		if rows.Scan(&worker, &id, &subject) == nil {
			members[worker+"/"+id] = subject
		}
	}
	if err := rows.Err(); err != nil {
		h.logf("session members: %v", err)
	}
	return members
}

// adminSession resolves the {workerID}/{sessionID} path of an admin route to
// any session on any worker: the Hub's record of it when there is one, and
// what its worker reports. It writes 404 when neither knows the session.
func (h *Hub) adminSession(w http.ResponseWriter, r *http.Request) (sessionSource, accountSessionRow, sessionModels, bool) {
	workerID, id := r.PathValue("workerID"), r.PathValue("sessionID")
	node := h.getNode(workerID)
	if !sessionIdentifier.MatchString(id) || node == nil {
		http.NotFound(w, r)
		return sessionSource{}, accountSessionRow{}, nil, false
	}
	ctx := r.Context()
	models := h.adminSessionModels(ctx)
	src := h.adminSessionSource(node, id)
	row := accountSessionRow{ID: id, WorkerID: node.ID, WorkerName: node.Name, WorkerOnline: node.Status == StatusOnline}
	recorded, err := h.hubSessionRecord(ctx, &row, models)
	if err != nil {
		http.Error(w, "Session access unavailable", http.StatusServiceUnavailable)
		return src, row, models, false
	}
	if !row.WorkerOnline {
		if !recorded {
			http.NotFound(w, r)
		}
		return src, row, models, recorded
	}
	readCtx, cancel := context.WithTimeout(ctx, 2*accountStatsTimeout)
	defer cancel()
	sess, err := h.workerSession(readCtx, src)
	switch {
	case err == nil:
		if !recorded {
			row.Workspace, row.Model, row.Title = sess.ProjectPath, sess.Model, sess.Title
			row.ModelLabel = models.label(row.Model)
			row.CreatedAt, row.UpdatedAt = sess.CreatedAt.UTC(), sess.UpdatedAt.UTC()
		}
		applySessionStats(&row, sess, models)
	case recorded:
		// The Hub's record is enough to show the session without counts.
	case errors.Is(err, errWorkerNoSession):
		http.NotFound(w, r)
		return src, row, models, false
	default:
		http.Error(w, "The worker did not answer", http.StatusBadGateway)
		return src, row, models, false
	}
	return src, row, models, true
}

// hubSessionRecord fills row from the Hub's record of the session, whoever
// started it, and reports whether there is one.
func (h *Hub) hubSessionRecord(ctx context.Context, row *accountSessionRow, models sessionModels) (bool, error) {
	if h.accounts == nil {
		return false, nil
	}
	var created, updated int64
	err := h.db.QueryRowContext(ctx, `SELECT s.workspace, s.model, s.title, s.created_at, s.updated_at, m.subject
 FROM hub_auth_sessions s JOIN hub_auth_members m ON m.id = s.member_id WHERE s.worker_id=? AND s.id=?`, row.WorkerID, row.ID).
		Scan(&row.Workspace, &row.Model, &row.Title, &created, &updated, &row.Member)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return false, nil
		}
		return false, err
	}
	row.ModelLabel = models.label(row.Model)
	row.CreatedAt, row.UpdatedAt = time.UnixMilli(created).UTC(), time.UnixMilli(updated).UTC()
	return true, nil
}

// adminSessionDetail answers GET /sessions/{workerID}/{sessionID}/detail.
func (h *Hub) adminSessionDetail(w http.ResponseWriter, r *http.Request) {
	if src, row, models, ok := h.adminSession(w, r); ok {
		writePageJSON(w, h.sessionDetail(r.Context(), src, row, models))
	}
}

// adminSessionMessages answers GET /sessions/{workerID}/{sessionID}/messages.
func (h *Hub) adminSessionMessages(w http.ResponseWriter, r *http.Request) {
	if src, row, _, ok := h.adminSession(w, r); ok {
		h.writeConversation(w, r, src, row.WorkerOnline)
	}
}

// adminSessionEvents answers GET /sessions/{workerID}/{sessionID}/events.
func (h *Hub) adminSessionEvents(w http.ResponseWriter, r *http.Request) {
	if src, row, _, ok := h.adminSession(w, r); ok {
		h.relaySessionEvents(w, r, src, row.WorkerOnline)
	}
}
