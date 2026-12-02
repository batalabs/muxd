// Copyright (c) 2026 muxd.sh by Bata Labs
// SPDX-License-Identifier: MIT

package hub

import (
	"context"
	"crypto/subtle"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/coreos/go-oidc/v3/oidc"
	"golang.org/x/oauth2"
)

const oidcCallbackPath = "/auth/oidc/callback"

type oidcSettings struct {
	issuer       string
	clientID     string
	clientSecret string
	origin       string
}

type hubOIDC struct {
	config   oauth2.Config
	verifier *oidc.IDTokenVerifier
	client   *http.Client
	issuer   string
}

type oidcRequest struct {
	state    string
	nonce    string
	verifier string
	device   bool
}

type oidcIdentity struct {
	issuer  string
	subject string
}

func initHubOIDC(ctx context.Context, settings oidcSettings) (*hubOIDC, error) {
	origin, err := secureOIDCURL(settings.origin)
	if err != nil || (origin.Path != "" && origin.Path != "/") {
		return nil, errors.New("Hub origin must be an HTTPS origin")
	}
	if _, err := secureOIDCURL(settings.issuer); err != nil {
		return nil, errors.New("OIDC issuer must use HTTPS")
	}
	if settings.clientID == "" {
		return nil, errors.New("OIDC client ID is required")
	}
	client := &http.Client{Timeout: 10 * time.Second}
	if injected, ok := ctx.Value(oauth2.HTTPClient).(*http.Client); ok && injected != nil {
		client.Transport = injected.Transport
	}
	// A discovered endpoint must not redirect a code, verifier, or secret.
	client.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	ctx = oidc.ClientContext(ctx, client)
	provider, err := oidc.NewProvider(ctx, settings.issuer)
	if err != nil {
		return nil, fmt.Errorf("OIDC discovery: %w", err)
	}
	endpoints := provider.Endpoint()
	if _, err := secureOIDCURL(endpoints.AuthURL); err != nil {
		return nil, errors.New("OIDC authorization endpoint must use HTTPS")
	}
	if _, err := secureOIDCURL(endpoints.TokenURL); err != nil {
		return nil, errors.New("OIDC token endpoint must use HTTPS")
	}
	var metadata struct {
		JWKS string `json:"jwks_uri"`
	}
	if err := provider.Claims(&metadata); err != nil {
		return nil, errors.New("OIDC discovery returned invalid provider metadata")
	}
	if _, err := secureOIDCURL(metadata.JWKS); err != nil {
		return nil, errors.New("OIDC signing key endpoint must use HTTPS")
	}
	return &hubOIDC{
		config: oauth2.Config{
			ClientID:     settings.clientID,
			ClientSecret: settings.clientSecret,
			Endpoint:     endpoints,
			RedirectURL:  strings.TrimRight(settings.origin, "/") + oidcCallbackPath,
			Scopes:       []string{oidc.ScopeOpenID},
		},
		verifier: provider.VerifierContext(ctx, &oidc.Config{ClientID: settings.clientID}),
		client:   client,
		issuer:   settings.issuer,
	}, nil
}

func secureOIDCURL(value string) (*url.URL, error) {
	parsed, err := url.Parse(value)
	if err != nil || parsed.Scheme != "https" || parsed.Hostname() == "" ||
		parsed.User != nil || parsed.Fragment != "" || parsed.RawQuery != "" || parsed.ForceQuery {
		return nil, errors.New("expected an HTTPS URL")
	}
	return parsed, nil
}

func (p *hubOIDC) begin() (oidcRequest, string, error) {
	state, _, err := newHubCredential()
	if err != nil {
		return oidcRequest{}, "", err
	}
	nonce, _, err := newHubCredential()
	if err != nil {
		return oidcRequest{}, "", err
	}
	req := oidcRequest{state: state, nonce: nonce, verifier: oauth2.GenerateVerifier()}
	location := p.config.AuthCodeURL(req.state, oidc.Nonce(req.nonce), oauth2.S256ChallengeOption(req.verifier))
	return req, location, nil
}

// finish validates the response against the request retained by the Hub.
// The caller must take that request from the browser-specific pending store once.
func (p *hubOIDC) finish(ctx context.Context, req oidcRequest, state, code string) (oidcIdentity, error) {
	if req.state == "" || req.nonce == "" || req.verifier == "" || code == "" ||
		subtle.ConstantTimeCompare([]byte(req.state), []byte(state)) != 1 {
		return oidcIdentity{}, errHubCredential
	}
	token, err := p.config.Exchange(oidc.ClientContext(ctx, p.client), code, oauth2.VerifierOption(req.verifier))
	if err != nil {
		return oidcIdentity{}, fmt.Errorf("OIDC code exchange: %w", err)
	}
	raw, _ := token.Extra("id_token").(string)
	id, err := p.verifier.Verify(ctx, raw)
	if err != nil || id.Issuer != p.issuer || id.Subject == "" || len(id.Audience) != 1 ||
		subtle.ConstantTimeCompare([]byte(id.Nonce), []byte(req.nonce)) != 1 {
		return oidcIdentity{}, errHubCredential
	}
	var claims struct {
		AuthorizedParty string `json:"azp"`
	}
	if err := id.Claims(&claims); err != nil || (claims.AuthorizedParty != "" && claims.AuthorizedParty != p.config.ClientID) {
		return oidcIdentity{}, errHubCredential
	}
	return oidcIdentity{issuer: id.Issuer, subject: id.Subject}, nil
}
