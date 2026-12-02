// Copyright (c) 2026 muxd.sh by Bata Labs
// SPDX-License-Identifier: MIT

package hub

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/batalabs/muxd/internal/provider"
)

const (
	accountCookie = "__Host-muxd_session"
	pendingCookie = "__Host-muxd_oidc"
)

// AccountConfig configures a self-hosted Hub behind a loopback HTTPS proxy.
type AccountConfig struct {
	Issuer       string
	ClientID     string
	ClientSecret string
	Origin       string
	OwnerSubject string
}

// hubAccounts is the shared Hub's sign-in configuration. Exactly one of
// provider (OpenID Connect) and password (built-in accounts) is set.
type hubAccounts struct {
	provider      *hubOIDC
	password      *passwordAuth
	issuer        string
	modelSecrets  hostedModelSecrets
	modelProvider func(string) (provider.Provider, error)
	// verifyModelKeys tries a hosted model's key with its provider before
	// saving it. Tests that add models with fixture keys turn it off.
	verifyModelKeys bool
	origin          string
	host            string
	pending         pendingOIDCRequests
	mode            TLSMode // zero value is TLSProxy
}

// EnableAccounts prepares sign-in before the Hub starts serving. The configured
// owner is a bootstrap identity. Restarting cannot reinstate a revoked member.
func (h *Hub) EnableAccounts(ctx context.Context, cfg AccountConfig) error {
	if cfg.OwnerSubject == "" {
		return errors.New("a Hub bootstrap owner subject is required")
	}
	if h.networkMode() == TLSHTTPPrivate {
		return errors.New("OpenID Connect needs an HTTPS Hub address; choose built-in TLS or your own certificate instead of plain HTTP")
	}
	if err := checkOIDCOwnerStart(ctx, h.db, cfg.Issuer); err != nil {
		return err
	}
	oidcProvider, err := initHubOIDC(ctx, oidcSettings{
		issuer: cfg.Issuer, clientID: cfg.ClientID, clientSecret: cfg.ClientSecret, origin: cfg.Origin,
	})
	if err != nil {
		return err
	}
	origin, err := secureOIDCURL(cfg.Origin)
	if err != nil {
		return fmt.Errorf("Hub origin: %w", err)
	}
	if err := bootstrapHubOwner(ctx, h.db, cfg.Issuer, cfg.OwnerSubject); err != nil {
		return fmt.Errorf("bootstrapping Hub owner: %w", err)
	}
	accounts := &hubAccounts{
		provider: oidcProvider, issuer: cfg.Issuer, modelSecrets: keyringModelSecrets{}, modelProvider: hostedUpstream, verifyModelKeys: true,
		origin: strings.TrimRight(cfg.Origin, "/"), host: origin.Host, mode: h.networkMode(),
	}
	if _, err := accounts.pending.sealer(); err != nil {
		return err
	}
	h.accounts = accounts
	h.bindForMode()
	return nil
}

func (a *hubAccounts) browserWriteAllowed(r *http.Request) bool {
	return r.Method == http.MethodGet || r.Method == http.MethodHead || r.Header.Get("Origin") == a.origin
}

func (h *Hub) browserPrincipal(r *http.Request) (hubDevice, error) {
	cookie, err := h.accounts.cookie(r, accountCookie)
	if err != nil {
		return hubDevice{}, errHubCredential
	}
	return authenticateHubDevice(r.Context(), h.db, cookie, browserDevice, time.Now())
}

func (h *Hub) webAccountHome(w http.ResponseWriter, r *http.Request) {
	if h.accounts == nil {
		h.withWebAuth(h.handleWebDashboard)(w, r)
		return
	}
	h.withAccountBrowser(h.accountHome)(w, r)
}

func (h *Hub) accountHome(w http.ResponseWriter, r *http.Request, device hubDevice) {
	if r.URL.Path != "/" {
		http.NotFound(w, r)
		return
	}
	if canAdminister(device.role) {
		h.handleWebDashboard(w, r)
		return
	}
	h.accountSessionsPage(w, r, device)
}

func (h *Hub) withAccountBrowser(next func(http.ResponseWriter, *http.Request, hubDevice)) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if !h.accounts.validRequest(r) || !h.accounts.browserWriteAllowed(r) {
			http.Error(w, "Invalid Hub request origin", http.StatusForbidden)
			return
		}
		device, err := h.browserPrincipal(r)
		if err != nil {
			if errors.Is(err, errHubCredential) && (r.Method == http.MethodGet || r.Method == http.MethodHead) {
				http.Redirect(w, r, "/login", http.StatusSeeOther)
			} else {
				http.Error(w, "Hub sign-in required", http.StatusUnauthorized)
			}
			return
		}
		next(w, r, device)
	}
}

func (h *Hub) beginBrowserSignIn(w http.ResponseWriter, r *http.Request) {
	if !h.accounts.validRequest(r) {
		http.Error(w, "Open the configured HTTPS Hub address", http.StatusForbidden)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	device := r.URL.Query().Get("device") == "1"
	if _, err := h.browserPrincipal(r); err == nil {
		if device {
			http.Redirect(w, r, "/auth/device", http.StatusSeeOther)
			return
		}
		http.Redirect(w, r, "/", http.StatusSeeOther)
		return
	}
	request, target, err := h.accounts.provider.begin()
	if err != nil {
		http.Error(w, "Could not start Hub sign-in", http.StatusServiceUnavailable)
		return
	}
	request.device = device
	browser, err := h.accounts.pending.add(request, time.Now())
	if err != nil {
		http.Error(w, "Could not start Hub sign-in. Try again shortly.", http.StatusServiceUnavailable)
		return
	}
	h.accounts.setCookie(w, pendingCookie, browser, int(oidcRequestLifetime.Seconds()))
	http.Redirect(w, r, target, http.StatusSeeOther)
}

func (h *Hub) finishBrowserSignIn(w http.ResponseWriter, r *http.Request) {
	if h.accounts == nil || h.accounts.provider == nil || !h.accounts.validRequest(r) {
		http.NotFound(w, r)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Referrer-Policy", "no-referrer")
	browser, err := h.accounts.cookie(r, pendingCookie)
	if err != nil {
		http.Error(w, "Start Hub sign-in again", http.StatusUnauthorized)
		return
	}
	h.accounts.setCookie(w, pendingCookie, "", -1)
	query := r.URL.Query()
	request, err := h.accounts.pending.take(query.Get("state"), browser, time.Now())
	if err != nil {
		http.Error(w, "Hub sign-in expired or was already used", http.StatusUnauthorized)
		return
	}
	identity, err := h.accounts.provider.finish(r.Context(), request, query.Get("state"), query.Get("code"))
	if err != nil {
		http.Error(w, "Hub sign-in could not be verified", http.StatusUnauthorized)
		return
	}
	if !h.accounts.pending.complete(request.state, time.Now()) {
		http.Error(w, "Hub sign-in expired or was already used", http.StatusUnauthorized)
		return
	}
	member, err := findHubMember(r.Context(), h.db, identity.issuer, identity.subject)
	if errors.Is(err, errHubCredential) {
		http.Error(w, "This account is not a member of this Hub", http.StatusForbidden)
		return
	}
	if err != nil {
		http.Error(w, "Hub membership is temporarily unavailable", http.StatusServiceUnavailable)
		return
	}
	_, secret, err := issueMemberDevice(r.Context(), h.db, member, browserDevice, browserDeviceLabel(r.UserAgent()), time.Now())
	if err != nil {
		http.Error(w, "Could not establish Hub session", http.StatusUnauthorized)
		return
	}
	h.accounts.setCookie(w, accountCookie, secret, int(browserLifetime.Seconds()))
	if request.device {
		http.Redirect(w, r, "/auth/device", http.StatusSeeOther)
		return
	}
	http.Redirect(w, r, "/", http.StatusSeeOther)
}

func accountBearer(r *http.Request) string {
	secret, found := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
	if !found {
		return ""
	}
	return secret
}

func (h *Hub) endBrowserSignIn(w http.ResponseWriter, r *http.Request) {
	if !h.accounts.validRequest(r) || !h.accounts.browserWriteAllowed(r) {
		http.Error(w, "Invalid Hub request origin", http.StatusForbidden)
		return
	}
	device, err := h.browserPrincipal(r)
	if err == nil {
		err = revokeHubDevice(r.Context(), h.db, device.id, time.Now())
	}
	if err != nil && !errors.Is(err, errHubCredential) {
		http.Error(w, "Could not revoke this Hub session", http.StatusServiceUnavailable)
		return
	}
	h.accounts.setCookie(w, accountCookie, "", -1)
	w.Header().Set("Cache-Control", "no-store")
	_, _ = w.Write([]byte("Signed out of the Hub."))
}
