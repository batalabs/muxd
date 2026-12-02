// Copyright (c) 2026 muxd.sh by Bata Labs
// SPDX-License-Identifier: MIT

package hub

import (
	"context"
	"database/sql"
	"errors"
	"html/template"
	"net/http"
	"strings"
	"time"
)

var workerAccessPage = template.Must(template.New("worker-access").Parse(simplePageHead + `{{define "title"}}Worker access{{end}}
<div><a class="back-link" href="/">Dashboard</a><h1>Worker access</h1></div>
{{if .Code}}
<section class="card">
<h2>Pairing code</h2>
<p>Run <code>muxd worker join {{.Hub}}</code> on the worker. Enter this code when prompted.</p>
<p><code><strong>{{.Code}}</strong></code></p>
<p class="field-help">This code is usable once and expires in ten minutes.</p>
<form class="inline-form" method="post" action="/access/workers/invites/{{.InviteID}}/revoke"><button class="btn btn-danger btn-sm" type="submit">Revoke unused code</button></form>
</section>
{{else}}
<section class="card">
<h2>Pair a worker</h2>
<form method="post" action="/access/workers/invite">
<div class="field"><label class="field-label" for="endpoint">Worker HTTPS address</label>
<input class="input" type="url" required name="endpoint" id="endpoint" maxlength="512"></div>
<button class="btn btn-primary" type="submit">Create pairing code</button></form>
</section>
<section class="card">
<h2>Paired workers</h2>
<ul class="list">{{range .Workers}}<li class="list-block">
<div class="row-head"><div><strong>{{.Name}}</strong> <span class="muted">{{if .Local}}this computer (loopback){{else}}{{.Endpoint}}{{end}}</span></div>
<form class="inline-form" method="post" action="/access/workers/{{.ID}}/revoke"><button class="btn btn-danger btn-sm" type="submit">Revoke worker</button></form></div>
<div class="sub-block"><p class="field-help">Members who can use this worker</p>
{{if .Grants}}<ul class="list">{{range .Grants}}<li><span>{{.Subject}}</span><form class="inline-form" method="post" action="/access/workers/{{.WorkerID}}/grants/{{.MemberID}}/revoke">
<button class="btn btn-danger btn-sm" type="submit">Remove access</button></form></li>{{end}}</ul>{{end}}
<form class="inline-form grow" method="post" action="/access/workers/{{.ID}}/grant">
{{if $.PasswordMode}}<input class="input" name="subject" required maxlength="32" aria-label="Username" placeholder="Member's username">
{{else}}<input class="input" name="subject" required maxlength="255" aria-label="Identity provider subject" placeholder="Member's identity provider subject">{{end}}
<button class="btn btn-sm" type="submit">Grant access</button></form></div>
</li>{{else}}<li><span class="muted">No workers paired yet. Create a pairing code above.</span></li>{{end}}</ul>
</section>
{{end}}` + simplePageFoot))

type enrolledWorker struct {
	ID, Name, Endpoint string
	Local              bool // runs inside the Hub process
	Grants             []memberWorkerGrant
}

type memberWorkerGrant struct{ WorkerID, MemberID, Subject string }

// workerPairing is a new pairing code. The code is a one-time secret: it is
// only in the response to the request that created it.
type workerPairing struct{ Hub, Code, InviteID string }

// workerAccessView is the Worker access page. It never holds a worker's
// credential, only pairing codes made by this request.
type workerAccessView struct {
	Page, Version string
	PasswordMode  bool
	Workers       []enrolledWorker
	// Members are the accounts with the member role, suggested when
	// granting access. Owners and admins already see every worker.
	Members []memberChoice
	Pairing *workerPairing `json:",omitempty"`
	Notice  string
}

var workerAccessNotices = map[string]string{
	"granted":      "Access granted. The member sees this worker in the terminal and under Your sessions.",
	"ungranted":    "Access removed.",
	"revoked":      "Worker revoked. It can no longer reach the Hub.",
	"code_revoked": "Pairing code revoked.",
	"paired":       "Pairing code created. It is shown only now.",
}

func renderWorkerAccess(w http.ResponseWriter, data any) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Content-Security-Policy", simplePageCSP)
	_ = workerAccessPage.Execute(w, data)
}

// enrolledWorkers lists the paired workers with an active credential and the
// members granted each one.
func (h *Hub) enrolledWorkers(ctx context.Context) ([]enrolledWorker, error) {
	rows, err := h.db.QueryContext(ctx, `
 SELECT w.id,w.name,w.endpoint,w.local FROM hub_auth_workers w WHERE EXISTS
 (SELECT 1 FROM hub_auth_devices d WHERE d.worker_id = w.id AND d.revoked_at IS NULL AND d.expires_at > ?)
 ORDER BY w.enrolled_at DESC`, time.Now().UnixMilli())
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	workers := []enrolledWorker{}
	for rows.Next() {
		var worker enrolledWorker
		if err := rows.Scan(&worker.ID, &worker.Name, &worker.Endpoint, &worker.Local); err != nil {
			return nil, err
		}
		workers = append(workers, worker)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	rows.Close()
	grants, err := h.db.QueryContext(ctx, `
 SELECT g.worker_id,m.id,m.subject FROM hub_auth_worker_grants g
 JOIN hub_auth_members m ON m.id = g.member_id
 WHERE m.issuer = ? AND m.revoked_at IS NULL ORDER BY m.subject`, h.accounts.issuer)
	if err != nil {
		return nil, err
	}
	defer grants.Close()
	byWorker := make(map[string][]memberWorkerGrant)
	for grants.Next() {
		var grant memberWorkerGrant
		if err := grants.Scan(&grant.WorkerID, &grant.MemberID, &grant.Subject); err != nil {
			return nil, err
		}
		byWorker[grant.WorkerID] = append(byWorker[grant.WorkerID], grant)
	}
	if err := grants.Err(); err != nil {
		return nil, err
	}
	for i := range workers {
		workers[i].Grants = byWorker[workers[i].ID]
	}
	return workers, nil
}

func (h *Hub) workerAccessView(ctx context.Context, notice string) (workerAccessView, error) {
	workers, err := h.enrolledWorkers(ctx)
	if err != nil {
		return workerAccessView{}, err
	}
	members, err := h.grantableMembers(ctx)
	if err != nil {
		return workerAccessView{}, err
	}
	return workerAccessView{Page: "worker_access", Version: h.version, PasswordMode: h.accounts.password != nil,
		Workers: workers, Members: members, Notice: notice}, nil
}

// workerAccess serves GET /access/workers.
func (h *Hub) workerAccess(w http.ResponseWriter, r *http.Request) {
	view, err := h.workerAccessView(r.Context(), "")
	if err != nil {
		http.Error(w, "Worker access unavailable", http.StatusServiceUnavailable)
		return
	}
	switch {
	case wantsJSON(r):
		writePageJSON(w, view)
	case h.reactPages():
		h.renderAccessShell(w, r, view.Page, "Worker access", view, false)
	default:
		renderWorkerAccess(w, struct {
			Code         string
			Workers      []enrolledWorker
			PasswordMode bool
		}{Workers: view.Workers, PasswordMode: view.PasswordMode})
	}
}

// workerAccessDone answers a successful action: the page data for the React
// page, or a redirect back to the page for a plain form post.
func (h *Hub) workerAccessDone(w http.ResponseWriter, r *http.Request, done string) {
	if !wantsJSON(r) {
		http.Redirect(w, r, "/access/workers", http.StatusSeeOther)
		return
	}
	view, err := h.workerAccessView(r.Context(), workerAccessNotices[done])
	if err != nil {
		http.Error(w, "Worker access unavailable", http.StatusServiceUnavailable)
		return
	}
	writePageJSON(w, view)
}

func (h *Hub) grantMemberWorker(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, 2048)
	if err := r.ParseForm(); err != nil {
		actionFailed(w, r, http.StatusBadRequest, "Invalid member form")
		return
	}
	subject := strings.TrimSpace(r.PostForm.Get("subject"))
	if h.accounts.password != nil {
		name, err := normalizeUsername(subject)
		if err != nil {
			actionFailed(w, r, http.StatusBadRequest, "Enter the member's username")
			return
		}
		subject = name
	}
	if subject == "" || len(subject) > 255 || h.accounts.issuer == "" {
		actionFailed(w, r, http.StatusBadRequest, "Enter the member's identity provider subject")
		return
	}
	err := h.storeMemberWorkerGrant(r, subject)
	switch {
	case errors.Is(err, sql.ErrNoRows):
		actionNotFound(w, r, "That worker is no longer paired")
	case errors.Is(err, errAdministratorGrant):
		actionFailed(w, r, http.StatusConflict, "Owners and admins already see every worker; grants are for members")
	case errors.Is(err, errHubCredential) && h.accounts.password != nil:
		actionFailed(w, r, http.StatusConflict, "No member has this username. Invite them from Members first.")
	case errors.Is(err, errHubCredential):
		actionFailed(w, r, http.StatusConflict, "This identity cannot be granted worker access")
	case err != nil:
		actionFailed(w, r, http.StatusServiceUnavailable, "Could not grant worker access")
	default:
		h.workerAccessDone(w, r, "granted")
	}
}

func (h *Hub) revokeMemberWorker(w http.ResponseWriter, r *http.Request) {
	_, err := h.db.ExecContext(r.Context(), "DELETE FROM hub_auth_worker_grants WHERE worker_id=? AND member_id=?", r.PathValue("id"), r.PathValue("memberID"))
	if err != nil {
		actionFailed(w, r, http.StatusServiceUnavailable, "Could not remove worker access")
		return
	}
	h.workerAccessDone(w, r, "ungranted")
}

func (h *Hub) createWorkerInvitation(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, 2048)
	if err := r.ParseForm(); err != nil {
		actionFailed(w, r, http.StatusBadRequest, "Invalid worker address")
		return
	}
	raw := strings.TrimSpace(r.PostForm.Get("endpoint"))
	endpoint, err := secureOIDCURL(raw)
	if err != nil || len(raw) > 512 || (endpoint.Path != "" && endpoint.Path != "/") {
		actionFailed(w, r, http.StatusBadRequest, "Enter the worker's HTTPS origin")
		return
	}
	invite, err := issueWorkerInvitation(r.Context(), h.db, strings.TrimRight(endpoint.String(), "/"), time.Now())
	if err != nil {
		actionFailed(w, r, http.StatusServiceUnavailable, "Could not create worker invitation")
		return
	}
	pairing := workerPairing{Hub: h.accounts.origin, Code: invite.secret, InviteID: invite.id}
	if !wantsJSON(r) {
		renderWorkerAccess(w, pairing)
		return
	}
	view, err := h.workerAccessView(r.Context(), workerAccessNotices["paired"])
	if err != nil {
		http.Error(w, "Worker access unavailable", http.StatusServiceUnavailable)
		return
	}
	view.Pairing = &pairing
	writePageJSON(w, view)
}

func (h *Hub) revokeWorkerAccess(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	h.workerOpsMu.Lock()
	defer h.workerOpsMu.Unlock()
	tx, err := h.db.BeginTx(r.Context(), nil)
	if err != nil {
		actionFailed(w, r, http.StatusServiceUnavailable, "Could not revoke worker")
		return
	}
	defer tx.Rollback()
	_, err = tx.ExecContext(r.Context(), "UPDATE hub_auth_devices SET revoked_at = ? WHERE worker_id = ? AND revoked_at IS NULL", time.Now().UnixMilli(), id)
	if err == nil {
		// A revoked same-machine worker stays revoked: the next Hub start
		// enrolls a new one, without this one's grants.
		_, err = tx.ExecContext(r.Context(), "UPDATE hub_auth_workers SET local = 0 WHERE id = ?", id)
	}
	if err == nil {
		_, err = tx.ExecContext(r.Context(), "DELETE FROM nodes WHERE id = ? AND endpoint <> ''", id)
	}
	if err == nil {
		err = tx.Commit()
	}
	if err != nil {
		actionFailed(w, r, http.StatusServiceUnavailable, "Could not revoke worker")
		return
	}
	h.mu.Lock()
	if node := h.nodes[id]; node != nil && node.Endpoint != "" {
		delete(h.nodes, id)
	}
	h.mu.Unlock()
	h.workerAccessDone(w, r, "revoked")
}

func (h *Hub) revokeWorkerCode(w http.ResponseWriter, r *http.Request) {
	if err := revokeWorkerInvitation(r.Context(), h.db, r.PathValue("id"), time.Now()); err != nil {
		actionFailed(w, r, http.StatusServiceUnavailable, "Could not revoke worker invitation")
		return
	}
	h.workerAccessDone(w, r, "code_revoked")
}

// memberChoice is a member the Grant access field suggests.
type memberChoice struct{ ID, Name string }

// grantableMembers lists the active accounts with the member role, by name.
func (h *Hub) grantableMembers(ctx context.Context) ([]memberChoice, error) {
	rows, err := h.db.QueryContext(ctx, `SELECT id,subject FROM hub_auth_members
 WHERE issuer=? AND role=? AND revoked_at IS NULL ORDER BY subject`, h.accounts.issuer, roleMember)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	members := make([]memberChoice, 0)
	for rows.Next() {
		var m memberChoice
		if err := rows.Scan(&m.ID, &m.Name); err != nil {
			return nil, err
		}
		members = append(members, m)
	}
	return members, rows.Err()
}
