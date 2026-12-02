// Copyright (c) 2026 muxd.sh by Bata Labs
// SPDX-License-Identifier: MIT

package hub

import (
	"context"
	"database/sql"
	"errors"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

func openIdentityTestDB(t *testing.T) *sql.DB {
	t.Helper()
	db, err := sql.Open("sqlite", filepath.Join(t.TempDir(), "hub.db")+"?_pragma=foreign_keys(1)&_pragma=busy_timeout(5000)")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	if err := migrateHub(db); err != nil {
		t.Fatal(err)
	}
	return db
}

func TestWorkerInvitationLifecycle(t *testing.T) {
	ctx := context.Background()
	db := openIdentityTestDB(t)
	now := time.Unix(2000, 0)
	invitation, err := issueWorkerInvitation(ctx, db, "https://worker.example", now)
	if err != nil {
		t.Fatal(err)
	}
	var wg sync.WaitGroup
	type result struct {
		device hubDevice
		secret string
		err    error
	}
	attempts := make(chan result, 8)
	for i := 0; i < cap(attempts); i++ {
		wg.Go(func() {
			device, secret, err := enrollWorker(ctx, db, invitation.secret, "Build Server", now)
			attempts <- result{device, secret, err}
		})
	}
	wg.Wait()
	close(attempts)
	var success result
	count := 0
	for result := range attempts {
		if result.err == nil {
			count++
			success = result
			continue
		}
		if !errors.Is(result.err, errHubCredential) {
			t.Fatal(result.err)
		}
	}
	if count != 1 {
		t.Fatalf("successful redemptions = %d", count)
	}
	if _, err := authenticateHubDevice(ctx, db, success.secret, browserDevice, now); !errors.Is(err, errHubCredential) {
		t.Fatalf("cross-kind authentication: %v", err)
	}
	got, err := authenticateHubDevice(ctx, db, success.secret, workerDevice, now)
	if err != nil || got.workerID != success.device.workerID || got.workerID == "" {
		t.Fatalf("worker principal: %+v, %v", got, err)
	}
	replacement, err := rotateHubDevice(ctx, db, success.secret, workerDevice, now)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := rotateHubDevice(ctx, db, success.secret, workerDevice, now); !errors.Is(err, errHubCredential) {
		t.Fatalf("rotated credential replay: %v", err)
	}
	if got, err := authenticateHubDevice(ctx, db, replacement, workerDevice, now); err != nil || got != success.device {
		t.Fatalf("rotation changed worker identity: %+v, %v", got, err)
	}
	later := now.Add(70 * 24 * time.Hour)
	if err := renewHubDevice(ctx, db, success.device, later); err != nil {
		t.Fatal(err)
	}
	active, err := authenticateHubDevice(ctx, db, replacement, workerDevice, now.Add(deviceLifetime))
	if err != nil || active.expires != later.Add(deviceLifetime).UnixMilli() || active.workerID != success.device.workerID {
		t.Fatal("renewal did not retain the live worker identity")
	}
	if err := revokeHubDevice(ctx, db, success.device.id, now); err != nil {
		t.Fatal(err)
	}
	if err := renewHubDevice(ctx, db, active, later); err != nil {
		t.Fatal(err)
	}
	if _, err := authenticateHubDevice(ctx, db, replacement, workerDevice, now); !errors.Is(err, errHubCredential) {
		t.Fatalf("revoked device: %v", err)
	}
	expired, err := issueWorkerInvitation(ctx, db, "https://worker.example", now)
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := enrollWorker(ctx, db, expired.secret, "Late worker", now.Add(10*time.Minute)); !errors.Is(err, errHubCredential) {
		t.Fatalf("expired invitation: %v", err)
	}
	revoked, err := issueWorkerInvitation(ctx, db, "https://worker.example", now)
	if err != nil {
		t.Fatal(err)
	}
	if err := revokeWorkerInvitation(ctx, db, revoked.id, now); err != nil {
		t.Fatal(err)
	}
	if _, _, err := enrollWorker(ctx, db, revoked.secret, "Revoked worker", now); !errors.Is(err, errHubCredential) {
		t.Fatalf("revoked invitation: %v", err)
	}
}

func TestHubMembershipRevokesDevices(t *testing.T) {
	ctx := context.Background()
	db := openIdentityTestDB(t)
	now := time.Unix(2000, 0)
	member, err := admitHubMember(ctx, db, "https://issuer.example", "stable-subject", "member")
	if err != nil {
		t.Fatal(err)
	}
	if id, err := findHubMember(ctx, db, "https://issuer.example", "stable-subject"); err != nil || id != member {
		t.Fatalf("member lookup: %q, %v", id, err)
	}
	if _, err := findHubMember(ctx, db, "https://other.example", "stable-subject"); !errors.Is(err, errHubCredential) {
		t.Fatalf("issuer mismatch: %v", err)
	}
	browser, browserSecret, err := issueMemberDevice(ctx, db, member, browserDevice, "Chrome", now)
	if err != nil {
		t.Fatal(err)
	}
	_, cliSecret, err := issueMemberDevice(ctx, db, member, cliDevice, "Terminal", now)
	if err != nil {
		t.Fatal(err)
	}
	got, err := authenticateHubDevice(ctx, db, browserSecret, browserDevice, now)
	if err != nil || got.memberID != member || got.role != "member" {
		t.Fatalf("member principal: %+v, %v", got, err)
	}
	if err := migrateHub(db); err != nil {
		t.Fatal(err)
	}
	var stored []byte
	if err := db.QueryRow("SELECT digest FROM hub_auth_devices WHERE id = ?", browser.id).Scan(&stored); err != nil {
		t.Fatal(err)
	}
	if string(stored) == browserSecret || len(stored) != 32 {
		t.Fatal("credential was not stored as a SHA-256 digest")
	}
	grant, err := beginCLIGrant(ctx, db, "Pending terminal", "203.0.113.1", now)
	if err != nil {
		t.Fatal(err)
	}
	if err := approveCLIGrant(ctx, db, grant.userCode, member, now); err != nil {
		t.Fatal(err)
	}
	if err := removeHubMember(ctx, db, member, now); err != nil {
		t.Fatal(err)
	}
	for kind, secret := range map[hubDeviceKind]string{browserDevice: browserSecret, cliDevice: cliSecret} {
		if _, err := authenticateHubDevice(ctx, db, secret, kind, now); !errors.Is(err, errHubCredential) {
			t.Fatalf("removed member device: %v", err)
		}
	}
	if _, _, err := issueMemberDevice(ctx, db, member, cliDevice, "Other terminal", now); !errors.Is(err, errHubCredential) {
		t.Fatalf("removed member minting: %v", err)
	}
	if _, err := admitHubMember(ctx, db, "https://issuer.example", "stable-subject", "member"); err != nil {
		t.Fatal(err)
	}
	if _, err := authenticateHubDevice(ctx, db, cliSecret, cliDevice, now); !errors.Is(err, errHubCredential) {
		t.Fatalf("reinstatement restored revoked device: %v", err)
	}
	if _, err := claimCLIGrant(ctx, db, grant.deviceCode, now.Add(cliPollInterval)); !errors.Is(err, errHubCredential) {
		t.Fatalf("reinstatement restored previous CLI approval: %v", err)
	}
}

func TestCheckOIDCOwnerStart(t *testing.T) {
	ctx := context.Background()
	const issuer = "https://issuer.example"
	passwordOwner := func(t *testing.T, db *sql.DB) {
		t.Helper()
		if _, err := createPasswordOwner(ctx, db, "owner", "$argon2id$v=19$m=1024,t=1,p=1$x$y", time.Now()); err != nil {
			t.Fatal(err)
		}
	}
	tests := []struct {
		name    string
		prepare func(*testing.T, *sql.DB)
		wantErr bool
	}{
		{name: "starts an empty Hub"},
		{name: "refuses a password Hub without an OIDC owner", prepare: passwordOwner, wantErr: true},
		{name: "starts a password Hub that already admitted the OIDC owner", prepare: func(t *testing.T, db *sql.DB) {
			passwordOwner(t, db)
			if _, err := admitHubMember(ctx, db, issuer, "owner-subject", "owner"); err != nil {
				t.Fatal(err)
			}
		}},
		{name: "refuses when the OIDC owner belongs to another issuer", prepare: func(t *testing.T, db *sql.DB) {
			passwordOwner(t, db)
			if _, err := admitHubMember(ctx, db, "https://other.example", "owner-subject", "owner"); err != nil {
				t.Fatal(err)
			}
		}, wantErr: true},
		{name: "refuses when the OIDC account is only a member", prepare: func(t *testing.T, db *sql.DB) {
			passwordOwner(t, db)
			if _, err := admitHubMember(ctx, db, issuer, "owner-subject", "member"); err != nil {
				t.Fatal(err)
			}
		}, wantErr: true},
		{name: "starts after the OIDC owner was removed and no password members exist", prepare: func(t *testing.T, db *sql.DB) {
			if err := bootstrapHubOwner(ctx, db, issuer, "owner-subject"); err != nil {
				t.Fatal(err)
			}
			id, err := findHubMember(ctx, db, issuer, "owner-subject")
			if err != nil {
				t.Fatal(err)
			}
			if err := removeHubMember(ctx, db, id, time.Now()); err != nil {
				t.Fatal(err)
			}
		}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			db := openIdentityTestDB(t)
			if tc.prepare != nil {
				tc.prepare(t, db)
			}
			err := checkOIDCOwnerStart(ctx, db, issuer)
			if (err != nil) != tc.wantErr {
				t.Fatalf("checkOIDCOwnerStart() error = %v, wantErr %v", err, tc.wantErr)
			}
		})
	}
}

func TestEnableAccountsRefusesPasswordHubWithoutOIDCOwner(t *testing.T) {
	ctx := context.Background()
	h := NewHub(openIdentityTestDB(t), nil, nil, "fixture")
	if _, err := createPasswordOwner(ctx, h.db, "owner", "$argon2id$v=19$m=1024,t=1,p=1$x$y", time.Now()); err != nil {
		t.Fatal(err)
	}
	err := h.EnableAccounts(ctx, AccountConfig{Issuer: "https://issuer.example", ClientID: "muxd", Origin: "https://hub.example", OwnerSubject: "owner-subject"})
	if err == nil || !strings.Contains(err.Error(), "built-in password") {
		t.Fatalf("EnableAccounts() error = %v, want a built-in password refusal", err)
	}
	if _, err := findHubMember(ctx, h.db, "https://issuer.example", "owner-subject"); !errors.Is(err, errHubCredential) {
		t.Fatalf("refused start still admitted the OIDC owner: %v", err)
	}
	if h.accounts != nil {
		t.Fatal("refused start configured accounts")
	}
}
