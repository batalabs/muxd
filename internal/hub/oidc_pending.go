// Copyright (c) 2026 muxd.sh by Bata Labs
// SPDX-License-Identifier: MIT

package hub

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"sync"
	"time"
)

const oidcRequestLifetime = 5 * time.Minute

// pendingOIDCContext binds sealed cookies to their purpose.
var pendingOIDCContext = []byte("muxd OIDC sign-in request v1")

// pendingOIDCRequests keeps each sign-in request in the browser that started
// it, sealed with AES-GCM under a key generated when the Hub starts. The Hub
// stores nothing per request, so unauthenticated sign-in starts cannot use up
// server state. Restarting the Hub invalidates sign-ins in progress.
//
// A request is single use: the callback's state must match the sealed one,
// it must not have expired, the cookie is cleared after the callback, and a
// state that already completed a sign-in is refused until it expires.
type pendingOIDCRequests struct {
	once sync.Once
	aead cipher.AEAD
	err  error

	mu   sync.Mutex
	used map[[sha256.Size]byte]time.Time
}

type sealedOIDCRequest struct {
	State    string `json:"s"`
	Nonce    string `json:"n"`
	Verifier string `json:"v"`
	Device   bool   `json:"d,omitempty"`
	Expires  int64  `json:"e"`
}

func (p *pendingOIDCRequests) sealer() (cipher.AEAD, error) {
	p.once.Do(func() {
		key := make([]byte, 32)
		if _, err := rand.Read(key); err != nil {
			p.err = fmt.Errorf("generating sign-in key: %w", err)
			return
		}
		block, err := aes.NewCipher(key)
		if err != nil {
			p.err = fmt.Errorf("creating sign-in cipher: %w", err)
			return
		}
		p.aead, p.err = cipher.NewGCM(block)
	})
	return p.aead, p.err
}

// add seals request into the value of the browser's pending sign-in cookie.
func (p *pendingOIDCRequests) add(request oidcRequest, now time.Time) (string, error) {
	if request.state == "" || request.nonce == "" || request.verifier == "" {
		return "", errors.New("incomplete OIDC request")
	}
	aead, err := p.sealer()
	if err != nil {
		return "", err
	}
	plain, err := json.Marshal(sealedOIDCRequest{
		State: request.state, Nonce: request.nonce, Verifier: request.verifier,
		Device: request.device, Expires: now.Add(oidcRequestLifetime).Unix(),
	})
	if err != nil {
		return "", fmt.Errorf("encoding sign-in request: %w", err)
	}
	nonce := make([]byte, aead.NonceSize(), aead.NonceSize()+len(plain)+aead.Overhead())
	if _, err := rand.Read(nonce); err != nil {
		return "", fmt.Errorf("generating sign-in nonce: %w", err)
	}
	return base64.RawURLEncoding.EncodeToString(aead.Seal(nonce, nonce, plain, pendingOIDCContext)), nil
}

// take opens the browser's cookie and returns its request when state matches
// and it has not expired or completed a sign-in already.
func (p *pendingOIDCRequests) take(state, cookie string, now time.Time) (oidcRequest, error) {
	aead, err := p.sealer()
	if err != nil {
		return oidcRequest{}, err
	}
	sealed, err := base64.RawURLEncoding.DecodeString(cookie)
	if err != nil || len(sealed) < aead.NonceSize()+aead.Overhead() {
		return oidcRequest{}, errHubCredential
	}
	plain, err := aead.Open(nil, sealed[:aead.NonceSize()], sealed[aead.NonceSize():], pendingOIDCContext)
	if err != nil {
		return oidcRequest{}, errHubCredential
	}
	var request sealedOIDCRequest
	if err := json.Unmarshal(plain, &request); err != nil || request.State == "" ||
		subtle.ConstantTimeCompare([]byte(request.State), []byte(state)) != 1 ||
		!now.Before(time.Unix(request.Expires, 0)) || p.wasUsed(request.State, now) {
		return oidcRequest{}, errHubCredential
	}
	return oidcRequest{state: request.State, nonce: request.Nonce, verifier: request.Verifier, device: request.Device}, nil
}

func (p *pendingOIDCRequests) wasUsed(state string, now time.Time) bool {
	key := sha256.Sum256([]byte(state))
	p.mu.Lock()
	defer p.mu.Unlock()
	until, found := p.used[key]
	return found && now.Before(until)
}

// complete records that state finished a verified sign-in. It reports false
// when another callback completed it first. Only identity-provider-verified
// callbacks reach this point, so unauthenticated requests cannot grow the set.
func (p *pendingOIDCRequests) complete(state string, now time.Time) bool {
	key := sha256.Sum256([]byte(state))
	p.mu.Lock()
	defer p.mu.Unlock()
	for k, until := range p.used {
		if !now.Before(until) {
			delete(p.used, k)
		}
	}
	if _, found := p.used[key]; found {
		return false
	}
	if p.used == nil {
		p.used = make(map[[sha256.Size]byte]time.Time)
	}
	p.used[key] = now.Add(oidcRequestLifetime)
	return true
}
