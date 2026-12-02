// Copyright (c) 2026 muxd.sh by Bata Labs
// SPDX-License-Identifier: MIT

package hub

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/url"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

// maxSessionTitle caps a session title set from the dashboard.
const maxSessionTitle = 200

// sessionSend sends one request to /api/sessions/{id}{suffix} on the
// session's worker, like sessionGet does for reads.
func (h *Hub) sessionSend(ctx context.Context, src sessionSource, method, suffix string, body []byte) (*http.Response, error) {
	origin, err := h.sessionWorkerURL(src)
	if err != nil {
		return nil, err
	}
	req, err := http.NewRequestWithContext(ctx, method, origin+"/api/sessions/"+src.id+suffix, bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Authorization", "Bearer "+src.node.Token)
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	return h.workerClient(sessionRequestTimeout).Do(req)
}

// cleanSessionTitle trims a title and folds control characters (newlines,
// tabs) into spaces. It reports false for an empty or too long title.
func cleanSessionTitle(raw string) (string, bool) {
	title := strings.TrimSpace(strings.Map(func(r rune) rune {
		if unicode.IsControl(r) {
			return ' '
		}
		return r
	}, raw))
	return title, title != "" && utf8.RuneCountInString(title) <= maxSessionTitle
}

// accountSessionRename and accountSessionDelete change a member's own session.
func (h *Hub) accountSessionRename(w http.ResponseWriter, r *http.Request, member hubDevice) {
	if src, row, _, ok := h.memberSession(w, r, member); ok {
		h.renameSession(w, r, src, row.WorkerOnline, member.memberID, false)
	}
}

func (h *Hub) accountSessionDelete(w http.ResponseWriter, r *http.Request, member hubDevice) {
	if src, row, _, ok := h.memberSession(w, r, member); ok {
		h.deleteSession(w, r, src, row.WorkerOnline, member.memberID, false)
	}
}

// adminSessionRename and adminSessionDelete change any session, for the
// owner and admins on the Hub's Sessions pages.
func (h *Hub) adminSessionRename(w http.ResponseWriter, r *http.Request) {
	if src, row, _, ok := h.adminSession(w, r); ok {
		h.renameSession(w, r, src, row.WorkerOnline, "", true)
	}
}

func (h *Hub) adminSessionDelete(w http.ResponseWriter, r *http.Request) {
	if src, row, _, ok := h.adminSession(w, r); ok {
		h.deleteSession(w, r, src, row.WorkerOnline, "", true)
	}
}

// renameSession sets a session's title on its worker and in the Hub's
// record. memberID limits the record update to that member's session; the
// admin pages pass "".
func (h *Hub) renameSession(w http.ResponseWriter, r *http.Request, src sessionSource, online bool, memberID string, admin bool) {
	r.Body = http.MaxBytesReader(w, r.Body, 4<<10)
	if err := r.ParseForm(); err != nil {
		actionFailed(w, r, http.StatusBadRequest, "Enter a title.")
		return
	}
	title, ok := cleanSessionTitle(r.PostForm.Get("title"))
	if !ok {
		actionFailed(w, r, http.StatusBadRequest, "Enter a title of up to 200 characters.")
		return
	}
	if !online {
		actionFailed(w, r, http.StatusServiceUnavailable, "The worker is offline. Rename the session when it is back.")
		return
	}
	body, _ := json.Marshal(map[string]string{"title": title})
	resp, err := h.sessionSend(r.Context(), src, http.MethodPost, "/title", body)
	if err != nil {
		actionFailed(w, r, http.StatusBadGateway, "The worker did not answer. Try again in a moment.")
		return
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		actionFailed(w, r, http.StatusBadGateway, "The worker could not rename the session.")
		return
	}
	query, args := "UPDATE hub_auth_sessions SET title=?,updated_at=? WHERE worker_id=? AND id=?", []any{title, time.Now().UnixMilli(), src.node.ID, src.id}
	if memberID != "" {
		query, args = query+" AND member_id=?", append(args, memberID)
	}
	if h.db != nil {
		if _, err := h.db.ExecContext(r.Context(), query, args...); err != nil {
			// The worker has the new title; the Hub's copy catches up on the next read.
			h.logf("renaming session record %s on worker %s: %v", src.id, src.node.ID, err)
		}
	}
	if wantsJSON(r) {
		writeHubJSON(w, http.StatusOK, map[string]string{"title": title})
		return
	}
	http.Redirect(w, r, sessionListURL(src, admin, true), http.StatusSeeOther)
}

// deleteSession deletes a session on its worker, which stops a running turn
// first, and drops the Hub's record of it. A session the worker no longer
// has counts as deleted.
func (h *Hub) deleteSession(w http.ResponseWriter, r *http.Request, src sessionSource, online bool, memberID string, admin bool) {
	if !online {
		actionFailed(w, r, http.StatusServiceUnavailable, "The worker is offline. Delete the session when it is back.")
		return
	}
	resp, err := h.sessionSend(r.Context(), src, http.MethodDelete, "", nil)
	if err != nil {
		actionFailed(w, r, http.StatusBadGateway, "The worker did not answer. Try again in a moment.")
		return
	}
	resp.Body.Close()
	if resp.StatusCode >= 300 && resp.StatusCode != http.StatusNotFound {
		actionFailed(w, r, http.StatusBadGateway, "The worker could not delete the session.")
		return
	}
	query, args := "DELETE FROM hub_auth_sessions WHERE worker_id=? AND id=?", []any{src.node.ID, src.id}
	if memberID != "" {
		query, args = query+" AND member_id=?", append(args, memberID)
	}
	if h.db != nil {
		if _, err := h.db.ExecContext(r.Context(), query, args...); err != nil {
			h.logf("deleting session record %s on worker %s: %v", src.id, src.node.ID, err)
		}
	}
	if wantsJSON(r) {
		writeHubJSON(w, http.StatusOK, map[string]bool{"deleted": true})
		return
	}
	http.Redirect(w, r, sessionListURL(src, admin, false), http.StatusSeeOther)
}

// sessionListURL is the session list a plain form returns to, with the
// session selected when it still exists.
func sessionListURL(src sessionSource, admin, keep bool) string {
	base := "/access/sessions"
	if admin {
		base = "/sessions"
	}
	if !keep {
		return base
	}
	return base + "?" + url.Values{"session": {src.id}, "worker": {src.node.ID}}.Encode()
}
