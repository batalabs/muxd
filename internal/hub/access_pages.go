// Copyright (c) 2026 muxd.sh by Bata Labs
// SPDX-License-Identifier: MIT

package hub

import (
	"io/fs"
	"net/http"
)

// The Access pages of a shared Hub (Worker access, Members, Signed-in
// devices, Change password) render inside the React dashboard shell when the
// bundle is embedded, and as plain server-rendered pages otherwise. Their
// actions answer the React page's fetch (Accept: application/json) with the
// new page data, or {"Error": message} with the same status a plain form post
// gets. Plain form posts keep their redirects and pages.

// reactPages reports whether the Access pages render in the React shell.
func (h *Hub) reactPages() bool {
	if h.plainPages {
		return false
	}
	_, err := fs.Stat(staticFS, "static/react/app.js")
	return err == nil
}

// writePageJSON answers the React page with its page data. Page data can hold
// a one-time link or code, so it is never cached.
func writePageJSON(w http.ResponseWriter, view any) {
	w.Header().Set("Cache-Control", "no-store")
	writeHubJSON(w, http.StatusOK, view)
}

// actionNotFound answers an action on something that no longer exists: a
// message for the React page, or the plain 404 page.
func actionNotFound(w http.ResponseWriter, r *http.Request, message string) {
	if wantsJSON(r) {
		writeHubJSON(w, http.StatusNotFound, map[string]string{"Error": message})
		return
	}
	http.NotFound(w, r)
}

// renderAccessShell renders an Access page inside the dashboard shell. view
// is the page data, with Page and Version set; memberMode limits the sidebar
// to the member's own pages.
func (h *Hub) renderAccessShell(w http.ResponseWriter, r *http.Request, page, title string, view any, memberMode bool) {
	w.Header().Set("Referrer-Policy", "same-origin")
	h.renderPage(w, r, page, title, &templateData{Access: view, MemberMode: memberMode})
}
