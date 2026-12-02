// Copyright (c) 2026 muxd.sh by Bata Labs
// SPDX-License-Identifier: MIT

package hub

import "net/http"

// sessionPageData is the React data of a session's own page. Admin pages
// read the session through /sessions/{workerID}/{sessionID}; a member's page
// reads it through /access/sessions/{workerID}/{sessionID}, which serves
// only the member's own sessions.
type sessionPageData struct {
	Page, Version string
	Session       accountSessionRow
	Admin         bool
}

// accountSessionView answers GET /access/sessions/{workerID}/{sessionID}/view:
// the page of one of the member's own sessions.
func (h *Hub) accountSessionView(w http.ResponseWriter, r *http.Request, member hubDevice) {
	_, row, _, ok := h.memberSession(w, r, member)
	if !ok {
		return
	}
	h.renderSessionPage(w, r, row, false, !canAdminister(member.role))
}

// adminSessionPage answers GET /sessions/{workerID}/{sessionID}: the page of
// any session, for the Hub's owner and admins.
func (h *Hub) adminSessionPage(w http.ResponseWriter, r *http.Request) {
	_, row, _, ok := h.adminSession(w, r)
	if !ok {
		return
	}
	h.renderSessionPage(w, r, row, true, false)
}

func (h *Hub) renderSessionPage(w http.ResponseWriter, r *http.Request, row accountSessionRow, admin, memberMode bool) {
	title := row.Title
	if title == "" {
		title = "Untitled session"
	}
	w.Header().Set("Referrer-Policy", "same-origin")
	h.renderPage(w, r, "session", title, &templateData{
		SessionPage: &sessionPageData{Page: "session", Version: h.version, Session: row, Admin: admin},
		MemberMode:  memberMode,
	})
}
