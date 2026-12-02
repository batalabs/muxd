// Copyright (c) 2026 muxd.sh by Bata Labs
// SPDX-License-Identifier: MIT

package hub

import (
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"net"
	"net/http"
	"strconv"
	"time"

	"github.com/batalabs/muxd/internal/config"
)

type dashboardTicket struct {
	digest [sha256.Size]byte
	until  time.Time
}

func (h *Hub) localDashboardRequest(r *http.Request) bool {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil || !net.ParseIP(host).IsLoopback() {
		return false
	}
	// Match the origin used by the local CLI, including the bound port.
	return h.accounts == nil && h.local && h.bindAddr == "127.0.0.1" && r.Host == net.JoinHostPort("127.0.0.1", strconv.Itoa(h.port))
}

func (h *Hub) authorizeLocalCLI(w http.ResponseWriter, r *http.Request) bool {
	if !h.localDashboardRequest(r) {
		http.NotFound(w, r)
		return false
	}
	if subtle.ConstantTimeCompare([]byte(r.Header.Get("Authorization")), []byte("Bearer "+h.token)) != 1 {
		http.Error(w, "Local Hub credential required", http.StatusUnauthorized)
		return false
	}
	return true
}

func (h *Hub) handleLocalStop(w http.ResponseWriter, r *http.Request) {
	if h.stopLocal == nil {
		http.NotFound(w, r)
		return
	}
	if !h.authorizeLocalCLI(w, r) {
		return
	}
	w.WriteHeader(http.StatusAccepted)
	h.stopLocal()
}

func (h *Hub) issueDashboardTicket(w http.ResponseWriter, r *http.Request) {
	if !h.authorizeLocalCLI(w, r) {
		return
	}
	var random [32]byte
	if _, err := rand.Read(random[:]); err != nil {
		http.Error(w, "could not create dashboard ticket", http.StatusInternalServerError)
		return
	}
	code := hex.EncodeToString(random[:])
	h.mu.Lock()
	h.dashboardTicket = dashboardTicket{digest: sha256.Sum256([]byte(code)), until: time.Now().Add(time.Minute)}
	h.mu.Unlock()
	w.Header().Set("Cache-Control", "no-store")
	writeHubJSON(w, http.StatusCreated, map[string]string{"path": "/local/dashboard?code=" + code})
}

func (h *Hub) consumeDashboardTicket(w http.ResponseWriter, r *http.Request) {
	if !h.localDashboardRequest(r) {
		http.NotFound(w, r)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Referrer-Policy", "no-referrer")
	digest := sha256.Sum256([]byte(r.URL.Query().Get("code")))
	h.mu.Lock()
	ticket := h.dashboardTicket
	valid := time.Now().Before(ticket.until) && subtle.ConstantTimeCompare(digest[:], ticket.digest[:]) == 1
	if valid {
		h.dashboardTicket = dashboardTicket{}
	}
	h.mu.Unlock()
	if !valid {
		http.Error(w, "Dashboard link expired. Run muxd dashboard again.", http.StatusUnauthorized)
		return
	}
	h.setBrowserAuth(w, r)
	if h.stopLocal != nil && config.LoadPreferences().Model == "" {
		http.Redirect(w, r, "/local/models", http.StatusSeeOther)
		return
	}
	http.Redirect(w, r, "/", http.StatusSeeOther)
}
