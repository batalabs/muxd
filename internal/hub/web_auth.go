// Copyright (c) 2026 muxd.sh by Bata Labs
// SPDX-License-Identifier: MIT

package hub

import (
	"crypto/subtle"
	"net/http"
	"net/url"
	"strings"
)

// withWebAuth checks for hub_token cookie and redirects to /login if missing.
func (h *Hub) withWebAuth(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if h.accounts != nil {
			h.withAdministrator(func(w http.ResponseWriter, r *http.Request, _ hubDevice) { next(w, r) })(w, r)
			return
		}
		cookie, err := r.Cookie("hub_token")
		if err != nil || !sameToken(cookie.Value, h.token) {
			http.Redirect(w, r, "/login", http.StatusSeeOther)
			return
		}
		if !sameOriginWrite(r) {
			http.Error(w, "Invalid Hub request origin", http.StatusForbidden)
			return
		}
		next(w, r)
	}
}

// sameOriginWrite rejects a state-changing request whose Origin names another
// host. The hub_token cookie is SameSite=Strict, but pages on other localhost
// ports are same-site, so browsers still attach the cookie to their requests.
// Browsers always send Origin on cross-origin writes; a request without one is
// allowed so non-browser clients keep working.
func sameOriginWrite(r *http.Request) bool {
	if r.Method == http.MethodGet || r.Method == http.MethodHead {
		return true
	}
	origin := r.Header.Get("Origin")
	if origin == "" {
		return true
	}
	u, err := url.Parse(origin)
	return err == nil && u.Host != "" && strings.EqualFold(u.Host, r.Host)
}

func (h *Hub) handleWebLogin(w http.ResponseWriter, r *http.Request) {
	if h.accounts != nil && h.accounts.password != nil {
		h.passwordLogin(w, r)
		return
	}
	if h.accounts != nil {
		if r.Method != http.MethodGet {
			http.Error(w, "Use browser sign-in for this Hub", http.StatusUnauthorized)
			return
		}
		h.beginBrowserSignIn(w, r)
		return
	}
	// The built-in Hub signs the browser in through a one-time ticket from
	// muxd dashboard; its credential is never typed into a form.
	if r.Method != http.MethodGet {
		http.Redirect(w, r, "/login", http.StatusSeeOther)
		return
	}
	if cookie, err := r.Cookie("hub_token"); err == nil && sameToken(cookie.Value, h.token) {
		http.Redirect(w, r, "/", http.StatusSeeOther)
		return
	}
	h.renderPage(w, r, "login", "Login", &templateData{})
}

func (h *Hub) setBrowserAuth(w http.ResponseWriter, r *http.Request) {
	// Set Secure only for HTTPS (breaks cookie on plain HTTP like localhost)
	isSecure := r.TLS != nil || r.Header.Get("X-Forwarded-Proto") == "https"

	http.SetCookie(w, &http.Cookie{
		Name:     "hub_token",
		Value:    h.token,
		Path:     "/",
		HttpOnly: true,
		Secure:   isSecure,
		SameSite: http.SameSiteStrictMode,
		MaxAge:   86400 * 30,
	})
}

func (h *Hub) handleWebLogout(w http.ResponseWriter, r *http.Request) {
	if h.accounts != nil {
		h.endBrowserSignIn(w, r)
		return
	}
	isSecure := r.TLS != nil || r.Header.Get("X-Forwarded-Proto") == "https"

	http.SetCookie(w, &http.Cookie{
		Name:     "hub_token",
		Value:    "",
		Path:     "/",
		HttpOnly: true,
		Secure:   isSecure,
		SameSite: http.SameSiteStrictMode,
		MaxAge:   -1,
	})
	http.Redirect(w, r, "/login", http.StatusSeeOther)
}

// sameToken compares a presented credential with the local Hub credential in constant time.
func sameToken(got, want string) bool {
	return got != "" && want != "" && subtle.ConstantTimeCompare([]byte(got), []byte(want)) == 1
}
