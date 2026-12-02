// Copyright (c) 2026 muxd.sh by Bata Labs
// SPDX-License-Identifier: MIT

package daemon

import (
	"crypto/subtle"
	"net/http"
)

// EnableHubToken gives a shared Hub its own credential for this worker and
// returns it. The worker role calls it, before registering, on a worker
// enrolled with a shared Hub. Routes wrapped with withOwnerAuth refuse that
// credential, so the Hub can run sessions but cannot read or change the
// worker's settings and keys or read its pairing token. The built-in local
// Hub keeps using the worker token.
func (s *Server) EnableHubToken() string {
	token := generateAuthToken()
	s.mu.Lock()
	s.hubToken = token
	s.mu.Unlock()
	return token
}

// HubAuthToken is the credential to register with the Hub: the separate
// Hub token when one is enabled, otherwise the worker token.
func (s *Server) HubAuthToken() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.hubToken != "" {
		return s.hubToken
	}
	return s.token
}

// authorize reports whether got is a valid credential and whether it is
// the separate Hub token.
func (s *Server) authorize(got string) (ok, viaHub bool) {
	s.mu.Lock()
	token, hubToken := s.token, s.hubToken
	s.mu.Unlock()
	if got == "" {
		return false, false
	}
	if token != "" && subtle.ConstantTimeCompare([]byte(got), []byte(token)) == 1 {
		return true, false
	}
	if hubToken != "" && subtle.ConstantTimeCompare([]byte(got), []byte(hubToken)) == 1 {
		return true, true
	}
	return false, false
}

// withOwnerAuth is withAuth for routes only the worker's owner may use: it
// refuses the shared Hub's credential.
func (s *Server) withOwnerAuth(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		ok, viaHub := s.authorize(authorizationToken(r))
		if !ok {
			writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "unauthorized"})
			return
		}
		if viaHub {
			writeJSON(w, http.StatusForbidden, map[string]string{"error": "a shared Hub cannot read or change this worker's settings"})
			return
		}
		r.Body = http.MaxBytesReader(w, r.Body, maxRequestBody)
		next(w, r)
	}
}
