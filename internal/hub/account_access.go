// Copyright (c) 2026 muxd.sh by Bata Labs
// SPDX-License-Identifier: MIT

package hub

import (
	"context"
	"html/template"
	"net/http"
	"strings"
	"time"
)

// The default action (Button) is destructive on every caller; a per-entry
// ActionLabel is a restoring action, so it gets a neutral button.
var accountAccessPage = template.Must(template.New("account-access").Parse(simplePageHead + `{{define "title"}}{{.Title}}{{end}}
<div><a class="back-link" href="/">Dashboard</a><h1>{{.Title}}</h1></div>
{{if .Help}}<p class="muted">{{.Help}}</p>{{end}}
<section class="card">
<ul class="list">{{range .Entries}}<li><div><span>{{.Label}}</span>{{if .Detail}} <span class="muted">({{.Detail}})</span>{{end}}</div>
{{if .Action}}<form class="inline-form" method="post" action="{{.Action}}">{{if .ActionLabel}}<button class="btn btn-sm" type="submit">{{.ActionLabel}}</button>{{else}}<button class="btn btn-danger btn-sm" type="submit">{{$.Button}}</button>{{end}}</form>{{end}}
</li>{{else}}<li><span class="muted">{{.Empty}}</span></li>{{end}}</ul>
</section>` + simplePageFoot))

type accessEntry struct{ Label, Detail, Action, ActionLabel string }

func renderAccessPage(w http.ResponseWriter, title, help, button, empty string, entries []accessEntry) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Content-Security-Policy", simplePageCSP)
	_ = accountAccessPage.Execute(w, struct {
		Title, Help, Button, Empty string
		Entries                    []accessEntry
	}{title, help, button, empty, entries})
}

// deviceRow is one signed-in browser or terminal of the viewer. It names the
// device by its row ID; the device's credential never leaves the database.
// SignedIn is when the device signed in (RFC 3339, UTC), so two browsers
// with the same label can be told apart.
type deviceRow struct {
	ID, Label, Kind, SignedIn, Expires string
	// ExpiresAt is the expiry as an RFC 3339 time, for "in 29 days"; Expires
	// is its date, which the plain page shows.
	ExpiresAt string
	Current   bool // the browser making this request
}

// devicesView is the Signed-in devices page.
type devicesView struct {
	Page, Version string
	Devices       []deviceRow
	Notice        string
}

// accountDeviceRows lists the active devices of account, newest first.
func (h *Hub) accountDeviceRows(ctx context.Context, account hubDevice) ([]deviceRow, error) {
	rows, err := h.db.QueryContext(ctx, `SELECT id,kind,label,created_at,expires_at FROM hub_auth_devices
 WHERE member_id=? AND revoked_at IS NULL AND expires_at > ? ORDER BY created_at DESC,id`, account.memberID, time.Now().UnixMilli())
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	devices := []deviceRow{}
	for rows.Next() {
		var d deviceRow
		var created, expiry int64
		if err := rows.Scan(&d.ID, &d.Kind, &d.Label, &created, &expiry); err != nil {
			return nil, err
		}
		d.SignedIn = time.UnixMilli(created).UTC().Format(time.RFC3339)
		d.Expires = time.UnixMilli(expiry).UTC().Format("2006-01-02")
		d.ExpiresAt = time.UnixMilli(expiry).UTC().Format(time.RFC3339)
		d.Current = d.ID == account.id
		devices = append(devices, d)
	}
	return devices, rows.Err()
}

func (h *Hub) buildDevicesView(ctx context.Context, account hubDevice, notice string) (devicesView, error) {
	devices, err := h.accountDeviceRows(ctx, account)
	return devicesView{Page: "devices", Version: h.version, Devices: devices, Notice: notice}, err
}

// accountDevices serves GET /access/devices to every signed-in account.
func (h *Hub) accountDevices(w http.ResponseWriter, r *http.Request, account hubDevice) {
	view, err := h.buildDevicesView(r.Context(), account, "")
	if err != nil {
		actionFailed(w, r, http.StatusServiceUnavailable, "Device list unavailable")
		return
	}
	switch {
	case wantsJSON(r):
		writePageJSON(w, view)
	case h.reactPages():
		h.renderAccessShell(w, r, view.Page, "Signed-in devices", view, !canAdminister(account.role))
	default:
		var entries []accessEntry
		for _, d := range view.Devices {
			detail := d.Kind + ", signed in " + strings.Replace(strings.TrimSuffix(d.SignedIn, "Z"), "T", " ", 1) + " UTC, expires " + d.Expires
			if d.Current {
				detail = "current browser, " + detail
			}
			entries = append(entries, accessEntry{Label: d.Label, Detail: detail, Action: "/access/devices/" + d.ID + "/revoke"})
		}
		renderAccessPage(w, "Signed-in devices", "", "Revoke device", "No active devices.", entries)
	}
}

func (h *Hub) revokeAccountDevice(w http.ResponseWriter, r *http.Request, account hubDevice) {
	id := r.PathValue("id")
	result, err := h.db.ExecContext(r.Context(), `UPDATE hub_auth_devices SET revoked_at=?
 WHERE id=? AND member_id=? AND revoked_at IS NULL`, time.Now().UnixMilli(), id, account.memberID)
	if err != nil {
		actionFailed(w, r, http.StatusServiceUnavailable, "Could not revoke device")
		return
	}
	affected, err := result.RowsAffected()
	if err != nil {
		actionFailed(w, r, http.StatusServiceUnavailable, "Could not revoke device")
		return
	}
	if affected == 0 {
		actionNotFound(w, r, "That device was already signed out")
		return
	}
	if id == account.id {
		h.accounts.setCookie(w, accountCookie, "", -1)
		if wantsJSON(r) {
			// The React page goes to sign-in itself: following a redirect
			// to an identity provider would fail inside fetch.
			writePageJSON(w, map[string]bool{"SignedOut": true})
			return
		}
		http.Redirect(w, r, "/login", http.StatusSeeOther)
		return
	}
	if !wantsJSON(r) {
		http.Redirect(w, r, "/access/devices", http.StatusSeeOther)
		return
	}
	view, err := h.buildDevicesView(r.Context(), account, "Device signed out. It must sign in again to reach this Hub.")
	if err != nil {
		actionFailed(w, r, http.StatusServiceUnavailable, "Device list unavailable")
		return
	}
	writePageJSON(w, view)
}

func (h *Hub) restoreAccountMember(w http.ResponseWriter, r *http.Request, actor hubDevice) {
	m, ok := h.manageableMember(w, r, actor)
	if !ok {
		return
	}
	if !m.removed {
		actionNotFound(w, r, m.subject+" was already readmitted")
		return
	}
	if _, err := h.db.ExecContext(r.Context(), "UPDATE hub_auth_members SET revoked_at=NULL WHERE id=? AND revoked_at IS NOT NULL", m.id); err != nil {
		actionFailed(w, r, http.StatusServiceUnavailable, "Could not readmit member")
		return
	}
	h.membersDone(w, r, actor, "restored")
}

func (h *Hub) revokeAccountMember(w http.ResponseWriter, r *http.Request, actor hubDevice) {
	m, ok := h.manageableMember(w, r, actor)
	if !ok {
		return
	}
	if m.removed {
		actionNotFound(w, r, m.subject+" was already removed")
		return
	}
	if err := removeHubMember(r.Context(), h.db, m.id, time.Now()); err != nil {
		actionFailed(w, r, http.StatusServiceUnavailable, "Could not remove member")
		return
	}
	h.membersDone(w, r, actor, "removed")
}
