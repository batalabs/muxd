// Copyright (c) 2026 muxd.sh by Bata Labs
// SPDX-License-Identifier: MIT

package hub

import (
	"context"
	"html/template"
	"net/http"
	"time"
)

// membersTemplate is the Members page for both sign-in modes. Simple pages
// allow no scripts, so "Remove admin" confirms with a <details> disclosure
// instead of the dashboard kit's ConfirmButton.
var membersTemplate = template.Must(template.New("members").Parse(simplePageHead + `{{define "title"}}Members{{end}}
<div><a class="back-link" href="/">Dashboard</a><h1>Members</h1></div>
{{with .Created}}<section class="card">
<h2>{{if .Username}}Password reset link for {{.Username}}{{else}}Invite link{{end}}</h2>
<p>{{if .Username}}Send this link to {{.Username}}. It lets them choose a new password and signs them out of every device.{{else}}Send this link to the person you are inviting. They choose their own username and password.{{end}}</p>
<p><code><strong>{{.URL}}</strong></code></p>
<p class="field-help">The link works once and expires in {{.Lifetime}}. It is shown only now.</p>
</section>{{end}}
{{if .PasswordMode}}<section class="card">
<h2>Invite a member</h2>
<form method="post" action="/access/members/invite"><button class="btn btn-primary" type="submit">Create invite link</button></form>
{{if .Invites}}<ul class="list">{{range .Invites}}<li><span>Unused invite link <span class="muted">(expires {{.Expires}})</span></span>
<form class="inline-form" method="post" action="/access/members/invites/{{.ID}}/revoke"><button class="btn btn-danger btn-sm" type="submit">Revoke</button></form></li>{{end}}</ul>{{end}}
</section>{{end}}
<section class="card">
<h2>Members</h2>
<ul class="list">{{range .Members}}<li data-member="{{.Username}}"><div><span>{{.Username}}</span> <span class="badge badge-{{.Role}}">{{.RoleLabel}}</span>{{if .Removed}} <span class="muted">(removed)</span>{{end}}</div>
<div class="inline-form">{{if .Removed}}{{if .CanManage}}<form class="inline-form" method="post" action="/access/members/{{.ID}}/restore"><button class="btn btn-sm" type="submit">Readmit member</button></form>{{end}}
{{else}}{{if .CanPromote}}<form class="inline-form" method="post" action="/access/members/{{.ID}}/admin"><button class="btn btn-sm" type="submit">Make admin</button></form>{{end}}
{{if .CanDemote}}<details class="confirm-action"><summary class="btn btn-sm">Remove admin</summary><form class="inline-form" method="post" action="/access/members/{{.ID}}/member"><span class="muted">{{.Username}} keeps their account as a member.</span><button class="btn btn-danger btn-sm" type="submit">Confirm remove admin</button></form></details>{{end}}
{{if and .CanManage $.PasswordMode}}<form class="inline-form" method="post" action="/access/members/{{.ID}}/reset"><button class="btn btn-sm" type="submit">Reset password</button></form>{{end}}
{{if .CanManage}}<form class="inline-form" method="post" action="/access/members/{{.ID}}/revoke"><button class="btn btn-danger btn-sm" type="submit">Remove member</button></form>{{end}}{{end}}</div>
</li>{{else}}<li><span class="muted">No members yet.</span></li>{{end}}</ul>
</section>
<p class="muted">{{if .PasswordMode}}{{else}}Add a member by granting worker access. {{end}}Members see only the workers granted to them in Worker access. Admins see every worker and can manage members; only the owner can make or remove admins. Removing a member signs them out of every device; readmitted members sign in again and need a new worker assignment.</p>` + simplePageFoot))

type createdMemberLink struct{ URL, Username, Lifetime string }

// membersPageRow is one account on the Members page with the actions the viewer
// may take on it. The server checks every action again.
type membersPageRow struct {
	ID, Username, Role, RoleLabel    string
	Removed                          bool
	CanManage, CanPromote, CanDemote bool
	// You marks the viewer's own account.
	You bool
}

var roleLabels = map[string]string{roleOwner: "Owner", roleAdmin: "Admin", roleMember: "Member"}

func newMemberRow(viewer string, m hubMember) membersPageRow {
	active := !m.removed
	return membersPageRow{ID: m.id, Username: m.subject, Role: m.role, RoleLabel: roleLabels[m.role], Removed: m.removed,
		CanManage:  canManageMember(viewer, m.role),
		CanPromote: active && canChangeRoles(viewer) && m.role == roleMember,
		CanDemote:  active && canChangeRoles(viewer) && m.role == roleAdmin}
}

// membersView is the Members page. Created is the invite or reset link made
// by this request: a one-time secret that is never stored or shown again.
type membersView struct {
	Page, Version string
	PasswordMode  bool
	Invites       []pendingInvite
	Members       []membersPageRow
	Created       *createdMemberLink `json:",omitempty"`
	Notice        string
}

var membersNotices = map[string]string{
	"removed":        "Member removed and signed out of every device.",
	"restored":       "Member readmitted. They sign in again and need a worker in Worker access.",
	"promoted":       "Member is now an admin.",
	"demoted":        "Admin is now a member.",
	"invite_revoked": "Invite link revoked.",
}

// accountMembers serves GET /access/members.
func (h *Hub) accountMembers(w http.ResponseWriter, r *http.Request, viewer hubDevice) {
	h.membersPage(w, r, viewer, nil)
}

// buildMembersView lists the accounts on this Hub with the actions viewer may
// take on each, and the unused invite links in password mode.
func (h *Hub) buildMembersView(ctx context.Context, viewer hubDevice, notice string) (membersView, error) {
	view := membersView{Page: "members", Version: h.version, PasswordMode: h.accounts.password != nil, Notice: notice,
		Invites: []pendingInvite{}, Members: []membersPageRow{}}
	if view.PasswordMode {
		invites, err := listMemberInvites(ctx, h.db, time.Now())
		if err != nil {
			return view, err
		}
		view.Invites = append(view.Invites, invites...)
	}
	rows, err := h.db.QueryContext(ctx, `SELECT id, subject, role, revoked_at IS NOT NULL FROM hub_auth_members
 WHERE issuer=? ORDER BY revoked_at IS NOT NULL, CASE role WHEN 'owner' THEN 0 WHEN 'admin' THEN 1 ELSE 2 END, subject`, h.accounts.issuer)
	if err != nil {
		return view, err
	}
	defer rows.Close()
	for rows.Next() {
		var m hubMember
		if err := rows.Scan(&m.id, &m.subject, &m.role, &m.removed); err != nil {
			return view, err
		}
		row := newMemberRow(viewer.role, m)
		row.You = m.id == viewer.memberID
		view.Members = append(view.Members, row)
	}
	return view, rows.Err()
}

// membersPage renders the Members page for viewer. created is the link made
// by this request, shown only in this response.
func (h *Hub) membersPage(w http.ResponseWriter, r *http.Request, viewer hubDevice, created *createdMemberLink) {
	view, err := h.buildMembersView(r.Context(), viewer, "")
	if err != nil {
		actionFailed(w, r, http.StatusServiceUnavailable, "Member list unavailable")
		return
	}
	view.Created = created
	switch {
	case wantsJSON(r):
		writePageJSON(w, view)
	case created == nil && h.reactPages():
		h.renderAccessShell(w, r, view.Page, "Members", view, false)
	default:
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("Referrer-Policy", "same-origin")
		w.Header().Set("Content-Security-Policy", simplePageCSP)
		_ = membersTemplate.Execute(w, view)
	}
}

// membersDone answers a successful member action: the page data for the
// React page, or a redirect back to Members for a plain form post.
func (h *Hub) membersDone(w http.ResponseWriter, r *http.Request, viewer hubDevice, done string) {
	if !wantsJSON(r) {
		http.Redirect(w, r, "/access/members", http.StatusSeeOther)
		return
	}
	view, err := h.buildMembersView(r.Context(), viewer, membersNotices[done])
	if err != nil {
		actionFailed(w, r, http.StatusServiceUnavailable, "Member list unavailable")
		return
	}
	writePageJSON(w, view)
}
