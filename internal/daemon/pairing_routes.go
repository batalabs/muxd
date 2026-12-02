// Copyright (c) 2026 muxd.sh by Bata Labs
// SPDX-License-Identifier: MIT

package daemon

import (
	"net/http"
	"strconv"

	"github.com/batalabs/muxd/internal/netutil"
)

func (s *Server) handleQRCode(w http.ResponseWriter, r *http.Request) {
	// Get preferred host from query param or auto-detect
	host := r.URL.Query().Get("host")
	if host == "" {
		// If bound to 0.0.0.0, try to get local IP; otherwise use bind address
		bindAddr := s.BindAddress()
		if bindAddr == "0.0.0.0" || bindAddr == "" {
			ips := netutil.GetLocalIPs()
			if len(ips) > 0 {
				host = ips[0]
			} else {
				host = "localhost"
			}
		} else {
			host = bindAddr
		}
	}

	port := s.port
	if override := r.URL.Query().Get("port"); override != "" {
		value, err := strconv.Atoi(override)
		if err != nil || value < 1 || value > 65535 {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid QR port"})
			return
		}
		port = value
	}
	token := s.AuthToken()
	w.Header().Set("Cache-Control", "no-store")

	// Parse size from query param, default to 256
	sizeStr := r.URL.Query().Get("size")
	size := 256
	if sizeStr != "" {
		if n, err := strconv.Atoi(sizeStr); err == nil && n > 0 && n <= 1024 {
			size = n
		}
	}

	// Check if ASCII format is requested
	format := r.URL.Query().Get("format")
	if format == "ascii" {
		ascii, err := netutil.GenerateQRCodeASCII(host, port, token)
		if err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
			return
		}
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		w.WriteHeader(http.StatusOK)
		w.Write([]byte(ascii))
		return
	}

	// Generate PNG QR code
	png, err := netutil.GenerateQRCode(host, port, token, size)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}

	w.Header().Set("Content-Type", "image/png")
	w.WriteHeader(http.StatusOK)
	w.Write(png)
}

func (s *Server) handleRegenerateToken(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	newToken, status, err := s.regenerateToken(authorizationToken(r))
	if err != nil {
		writeJSON(w, status, map[string]string{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{
		"status": "ok",
		"token":  newToken,
	})
}
