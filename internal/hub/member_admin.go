// Copyright (c) 2026 muxd.sh by Bata Labs
// SPDX-License-Identifier: MIT

package hub

import (
	"database/sql"
	"errors"
	"html/template"
	"net/http"
)

const (
	msgAdministratorOnly = "This dashboard page requires a Hub owner or admin account"
	msgOwnerProtected    = "The Hub owner cannot be removed, readmitted, reset or demoted from the dashboard"
	msgOwnerManagesAdmin = "Only the Hub owner can remove, readmit or reset an admin"
	msgOwnerChangesRoles = "Only the Hub owner can make or remove admins"
)

// withAdministrator serves a dashboard route to the owner and admins only.
func (h *Hub) withAdministrator(next func(http.ResponseWriter, *http.Request, hubDevice)) http.HandlerFunc {
	return h.withAccountBrowser(func(w http.ResponseWriter, r *http.Request, device hubDevice) {
		if !canAdminister(device.role) {
			administratorOnly(w, r)
			return
		}
		next(w, r, device)
	})
}

var administratorOnlyPage = template.Must(template.New("admin-only").Parse(simplePageHead + `{{define "title"}}Owners and admins only{{end}}
<h1>Owners and admins only</h1>
<p class="muted">This page needs a Hub owner or admin account. Ask one of them if you need something on it.</p>
<p><a class="btn btn-primary" href="/access/sessions">Go to Your sessions</a></p>` + simplePageFoot))

// administratorOnly refuses a member: a page with a way back when a browser
// opens an admin page, and the plain error for actions and page data.
func administratorOnly(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet || wantsJSON(r) {
		actionFailed(w, r, http.StatusForbidden, msgAdministratorOnly)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Content-Security-Policy", simplePageCSP)
	w.WriteHeader(http.StatusForbidden)
	_ = administratorOnlyPage.Execute(w, nil)
}

// hubMember is one row of hub_auth_members.
type hubMember struct {
	id, subject, role string
	removed           bool
}

// pathMember loads the account named by the {id} path value on this Hub's
// issuer, answering 404 when there is none.
func (h *Hub) pathMember(w http.ResponseWriter, r *http.Request) (hubMember, bool) {
	var m hubMember
	err := h.db.QueryRowContext(r.Context(), `SELECT id, subject, role, revoked_at IS NOT NULL FROM hub_auth_members
 WHERE id=? AND issuer=?`, r.PathValue("id"), h.accounts.issuer).Scan(&m.id, &m.subject, &m.role, &m.removed)
	if errors.Is(err, sql.ErrNoRows) {
		actionNotFound(w, r, "That account is not on this Hub")
		return m, false
	}
	if err != nil {
		actionFailed(w, r, http.StatusServiceUnavailable, "Member list unavailable")
		return m, false
	}
	return m, true
}

// manageableMember loads the {id} account and checks that actor may remove,
// readmit or reset it.
func (h *Hub) manageableMember(w http.ResponseWriter, r *http.Request, actor hubDevice) (hubMember, bool) {
	m, ok := h.pathMember(w, r)
	if !ok {
		return m, false
	}
	if !canManageMember(actor.role, m.role) {
		message := msgOwnerManagesAdmin
		if m.role == roleOwner {
			message = msgOwnerProtected
		}
		actionFailed(w, r, http.StatusForbidden, message)
		return m, false
	}
	return m, true
}

// promoteMember serves POST /access/members/{id}/admin.
func (h *Hub) promoteMember(w http.ResponseWriter, r *http.Request, actor hubDevice) {
	h.changeMemberRole(w, r, actor, roleMember, roleAdmin)
}

// demoteMember serves POST /access/members/{id}/member.
func (h *Hub) demoteMember(w http.ResponseWriter, r *http.Request, actor hubDevice) {
	h.changeMemberRole(w, r, actor, roleAdmin, roleMember)
}

func (h *Hub) changeMemberRole(w http.ResponseWriter, r *http.Request, actor hubDevice, from, to string) {
	if !canChangeRoles(actor.role) {
		actionFailed(w, r, http.StatusForbidden, msgOwnerChangesRoles)
		return
	}
	m, ok := h.pathMember(w, r)
	if !ok {
		return
	}
	switch {
	case m.role == roleOwner:
		actionFailed(w, r, http.StatusForbidden, "The Hub owner's role cannot be changed")
		return
	case m.removed:
		actionFailed(w, r, http.StatusConflict, m.subject+" was removed from this Hub; readmit them first")
		return
	case m.role != from:
		actionFailed(w, r, http.StatusConflict, m.subject+" is already "+roleArticle(to))
		return
	}
	err := setMemberRole(r.Context(), h.db, h.accounts.issuer, m.id, from, to)
	if errors.Is(err, errMemberRole) {
		actionFailed(w, r, http.StatusConflict, "The member changed while you were editing; reload Members and try again")
		return
	}
	if err != nil {
		actionFailed(w, r, http.StatusServiceUnavailable, "Could not change the member's role")
		return
	}
	done := "demoted"
	if to == roleAdmin {
		done = "promoted"
	}
	h.membersDone(w, r, actor, done)
}

func roleArticle(role string) string {
	if role == roleAdmin {
		return "an admin"
	}
	return "a member"
}
