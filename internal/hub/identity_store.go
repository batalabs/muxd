// Copyright (c) 2026 muxd.sh by Bata Labs
// SPDX-License-Identifier: MIT

package hub

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/base64"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/batalabs/muxd/internal/domain"
)

type hubDeviceKind string

const (
	browserDevice       hubDeviceKind = "browser"
	cliDevice           hubDeviceKind = "cli"
	workerDevice        hubDeviceKind = "worker"
	browserLifetime                   = 24 * time.Hour
	deviceLifetime                    = 90 * 24 * time.Hour
	deviceRenewalWindow               = 30 * 24 * time.Hour
	invitationLifetime                = 10 * time.Minute
)

var errHubCredential = errors.New("invalid, expired, or revoked Hub credential")

type hubDevice struct {
	id       string
	memberID string
	workerID string
	role     string
	expires  int64
}

type workerInvitation struct {
	id        string
	secret    string
	expiresAt time.Time
}

func migrateHubIdentity(db *sql.DB) error {
	tx, err := db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	_, err = tx.Exec(`
 CREATE TABLE IF NOT EXISTS hub_auth_members` + memberTableSQL + `;
 CREATE TABLE IF NOT EXISTS hub_auth_workers (
  id TEXT PRIMARY KEY,
  name TEXT NOT NULL,
  enrolled_at INTEGER NOT NULL
 );
 CREATE TABLE IF NOT EXISTS hub_auth_devices (
  id TEXT PRIMARY KEY,
  kind TEXT NOT NULL CHECK (kind IN ('browser', 'cli', 'worker')),
  label TEXT NOT NULL,
  member_id TEXT REFERENCES hub_auth_members(id),
  worker_id TEXT REFERENCES hub_auth_workers(id),
  digest BLOB NOT NULL UNIQUE CHECK (length(digest) = 32),
  created_at INTEGER NOT NULL,
  expires_at INTEGER NOT NULL,
  revoked_at INTEGER,
  CHECK ((kind = 'worker' AND worker_id IS NOT NULL AND member_id IS NULL)
      OR (kind IN ('browser', 'cli') AND member_id IS NOT NULL AND worker_id IS NULL))
 );
 CREATE INDEX IF NOT EXISTS hub_auth_devices_member ON hub_auth_devices (member_id);
 CREATE TABLE IF NOT EXISTS hub_auth_worker_invites (
  id TEXT PRIMARY KEY,
  digest BLOB NOT NULL UNIQUE CHECK (length(digest) = 32),
  expires_at INTEGER NOT NULL,
  used_at INTEGER,
  revoked_at INTEGER
 );
 CREATE TABLE IF NOT EXISTS hub_auth_cli_grants (
  device_digest BLOB PRIMARY KEY NOT NULL CHECK (length(device_digest) = 32),
  user_digest BLOB NOT NULL UNIQUE CHECK (length(user_digest) = 32),
  label TEXT NOT NULL,
  expires_at INTEGER NOT NULL,
  next_poll INTEGER NOT NULL,
  approved_member TEXT REFERENCES hub_auth_members(id),
  used_at INTEGER
 );
 CREATE TABLE IF NOT EXISTS hub_auth_worker_grants (
  member_id TEXT NOT NULL REFERENCES hub_auth_members(id),
  worker_id TEXT NOT NULL REFERENCES hub_auth_workers(id),
  PRIMARY KEY(member_id, worker_id)
 );
 CREATE TABLE IF NOT EXISTS hub_auth_sessions (
  worker_id TEXT NOT NULL REFERENCES hub_auth_workers(id),
  id TEXT NOT NULL,
  member_id TEXT NOT NULL REFERENCES hub_auth_members(id),
  workspace TEXT NOT NULL,
  model TEXT NOT NULL,
  title TEXT NOT NULL DEFAULT '',
  created_at INTEGER NOT NULL,
  updated_at INTEGER NOT NULL,
  PRIMARY KEY(worker_id, id)
 );
 CREATE INDEX IF NOT EXISTS hub_auth_sessions_member ON hub_auth_sessions(member_id, worker_id, updated_at);
 CREATE TABLE IF NOT EXISTS hub_hosted_models (
  id TEXT PRIMARY KEY,
  label TEXT NOT NULL,
  provider TEXT NOT NULL,
  upstream_model TEXT NOT NULL,
  UNIQUE(provider, upstream_model)
 );
 CREATE TABLE IF NOT EXISTS hub_inference_grants (
  digest BLOB PRIMARY KEY CHECK(length(digest)=32),
  worker_id TEXT NOT NULL,
  session_id TEXT NOT NULL,
  model_id TEXT NOT NULL REFERENCES hub_hosted_models(id),
  expires_at INTEGER NOT NULL,
  FOREIGN KEY(worker_id,session_id) REFERENCES hub_auth_sessions(worker_id,id) ON DELETE CASCADE
 );
 CREATE INDEX IF NOT EXISTS hub_inference_grants_expiry ON hub_inference_grants(expires_at);
 CREATE TABLE IF NOT EXISTS hub_auth_passwords (
  member_id TEXT PRIMARY KEY REFERENCES hub_auth_members(id),
  hash TEXT NOT NULL,
  updated_at INTEGER NOT NULL
 );
 CREATE TABLE IF NOT EXISTS hub_auth_member_invites (
  id TEXT PRIMARY KEY,
  digest BLOB NOT NULL UNIQUE CHECK (length(digest) = 32),
  kind TEXT NOT NULL CHECK (kind IN ('invite', 'reset')),
  member_id TEXT REFERENCES hub_auth_members(id),
  created_at INTEGER NOT NULL,
  expires_at INTEGER NOT NULL,
  used_at INTEGER,
  revoked_at INTEGER
 );`)
	if err != nil {
		return err
	}
	for _, table := range []string{"hub_auth_workers", "hub_auth_worker_invites"} {
		var exists int
		if err := tx.QueryRow("SELECT count(*) FROM pragma_table_info(?) WHERE name = 'endpoint'", table).Scan(&exists); err != nil {
			return err
		}
		if exists == 0 {
			if _, err := tx.Exec("ALTER TABLE " + table + " ADD COLUMN endpoint TEXT NOT NULL DEFAULT ''"); err != nil {
				return err
			}
		}
	}
	// The worker a shared Hub runs in its own process is marked local; only
	// it may have a plain-HTTP loopback endpoint.
	var hasLocal int
	if err := tx.QueryRow("SELECT count(*) FROM pragma_table_info('hub_auth_workers') WHERE name = 'local'").Scan(&hasLocal); err != nil {
		return err
	}
	if hasLocal == 0 {
		if _, err := tx.Exec("ALTER TABLE hub_auth_workers ADD COLUMN local INTEGER NOT NULL DEFAULT 0"); err != nil {
			return err
		}
	}
	// Pending terminal sign-ins record a digest of the client address for
	// the per-client limit.
	var hasClient int
	if err := tx.QueryRow("SELECT count(*) FROM pragma_table_info('hub_auth_cli_grants') WHERE name = 'client_digest'").Scan(&hasClient); err != nil {
		return err
	}
	if hasClient == 0 {
		if _, err := tx.Exec("ALTER TABLE hub_auth_cli_grants ADD COLUMN client_digest BLOB NOT NULL DEFAULT x''"); err != nil {
			return err
		}
	}
	// Execution grants record when they were issued, for their lifetime cap.
	// Grants from before the column get 0, so they are never renewed and
	// lapse within one lifetime.
	var hasIssued int
	if err := tx.QueryRow("SELECT count(*) FROM pragma_table_info('hub_inference_grants') WHERE name = 'issued_at'").Scan(&hasIssued); err != nil {
		return err
	}
	if hasIssued == 0 {
		if _, err := tx.Exec("ALTER TABLE hub_inference_grants ADD COLUMN issued_at INTEGER NOT NULL DEFAULT 0"); err != nil {
			return err
		}
	}
	// Dispatch origin: how many hand-offs led to a session, and which worker
	// started it. Sessions created by a person have depth 0.
	for column, definition := range map[string]string{
		"dispatch_depth":  "INTEGER NOT NULL DEFAULT 0",
		"dispatched_from": "TEXT NOT NULL DEFAULT ''",
	} {
		var exists int
		if err := tx.QueryRow("SELECT count(*) FROM pragma_table_info('hub_auth_sessions') WHERE name = ?", column).Scan(&exists); err != nil {
			return err
		}
		if exists == 0 {
			if _, err := tx.Exec("ALTER TABLE hub_auth_sessions ADD COLUMN " + column + " " + definition); err != nil {
				return err
			}
		}
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	return migrateMemberRoles(db)
}

// bootstrapHubOwner admits the configured owner only on an empty membership table.
func bootstrapHubOwner(ctx context.Context, db *sql.DB, issuer, subject string) error {
	_, err := db.ExecContext(ctx, `
		INSERT INTO hub_auth_members (id, issuer, subject, role)
		SELECT ?, ?, ?, 'owner'
		WHERE NOT EXISTS (SELECT 1 FROM hub_auth_members)`, domain.NewUUID(), issuer, subject)
	return err
}

// checkOIDCOwnerStart refuses OpenID Connect mode on a Hub whose members use
// built-in passwords unless an active owner from issuer already exists.
// bootstrapHubOwner only admits on an empty table, so starting anyway would
// leave the configured owner unable to sign in.
func checkOIDCOwnerStart(ctx context.Context, db *sql.DB, issuer string) error {
	var oidcOwner, passwordMembers bool
	err := db.QueryRowContext(ctx, `SELECT
 EXISTS (SELECT 1 FROM hub_auth_members WHERE role='owner' AND issuer=? AND revoked_at IS NULL),
 EXISTS (SELECT 1 FROM hub_auth_members WHERE issuer=? AND revoked_at IS NULL)`, issuer, passwordIssuer).Scan(&oidcOwner, &passwordMembers)
	if err != nil {
		return fmt.Errorf("reading Hub owner: %w", err)
	}
	if passwordMembers && !oidcOwner {
		return errors.New("this Hub's members sign in with built-in passwords; remove the MUXD_HUB_OIDC_* settings to start it")
	}
	return nil
}

// admitHubMember is for an administrator-approved identity. Verified email
// addresses do not establish membership or replace the issuer/subject key.
func admitHubMember(ctx context.Context, db *sql.DB, issuer, subject, role string) (string, error) {
	if issuer == "" || subject == "" || !validMemberRole(role) {
		return "", errors.New("issuer, subject, and a valid member role are required")
	}
	var id string
	err := db.QueryRowContext(ctx, `
 INSERT INTO hub_auth_members (id, issuer, subject, role) VALUES (?, ?, ?, ?)
 ON CONFLICT (issuer, subject) DO UPDATE SET role = excluded.role, revoked_at = NULL
 RETURNING id`, domain.NewUUID(), issuer, subject, role).Scan(&id)
	return id, err
}

func removeHubMember(ctx context.Context, db *sql.DB, id string, now time.Time) error {
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	timestamp := now.UnixMilli()
	if _, err := tx.ExecContext(ctx, "UPDATE hub_auth_members SET revoked_at = ? WHERE id = ? AND revoked_at IS NULL", timestamp, id); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, "UPDATE hub_auth_devices SET revoked_at = ? WHERE member_id = ? AND revoked_at IS NULL", timestamp, id); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, "UPDATE hub_auth_cli_grants SET used_at = ? WHERE approved_member = ? AND used_at IS NULL", timestamp, id); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, "DELETE FROM hub_auth_worker_grants WHERE member_id = ?", id); err != nil {
		return err
	}
	return tx.Commit()
}

// findHubMember resolves an already admitted, currently active OIDC identity.
func findHubMember(ctx context.Context, db *sql.DB, issuer, subject string) (string, error) {
	var id string
	err := db.QueryRowContext(ctx, `
		SELECT id FROM hub_auth_members
		WHERE issuer = ? AND subject = ? AND revoked_at IS NULL`, issuer, subject).Scan(&id)
	if errors.Is(err, sql.ErrNoRows) {
		err = errHubCredential
	}
	return id, err
}

func issueMemberDevice(ctx context.Context, db *sql.DB, memberID string, kind hubDeviceKind, label string, now time.Time) (hubDevice, string, error) {
	lifetime := deviceLifetime
	switch kind {
	case browserDevice:
		lifetime = browserLifetime
	case cliDevice:
	default:
		return hubDevice{}, "", errors.New("member devices must be browser or CLI devices")
	}
	secret, digest, err := newHubCredential()
	if err != nil {
		return hubDevice{}, "", err
	}
	device := hubDevice{id: domain.NewUUID(), memberID: memberID, expires: now.Add(lifetime).UnixMilli()}
	err = db.QueryRowContext(ctx, `
 INSERT INTO hub_auth_devices (id, kind, label, member_id, digest, created_at, expires_at)
 SELECT ?, ?, ?, id, ?, ?, ? FROM hub_auth_members WHERE id = ? AND revoked_at IS NULL
 RETURNING id`, device.id, kind, label, digest[:], now.UnixMilli(), now.Add(lifetime).UnixMilli(), memberID).Scan(&device.id)
	if errors.Is(err, sql.ErrNoRows) {
		err = errHubCredential
	}
	if err != nil {
		return hubDevice{}, "", err
	}
	return device, secret, nil
}

func authenticateHubDevice(ctx context.Context, db *sql.DB, secret string, kind hubDeviceKind, now time.Time) (hubDevice, error) {
	if len(secret) != base64.RawURLEncoding.EncodedLen(32) {
		return hubDevice{}, errHubCredential
	}
	digest := sha256.Sum256([]byte(secret))
	var device hubDevice
	err := db.QueryRowContext(ctx, `
 SELECT d.id, coalesce(d.member_id, ''), coalesce(d.worker_id, ''), coalesce(m.role, ''), d.expires_at
 FROM hub_auth_devices d LEFT JOIN hub_auth_members m ON m.id = d.member_id
 WHERE d.digest = ? AND d.kind = ? AND d.expires_at > ? AND d.revoked_at IS NULL
 AND (d.member_id IS NULL OR (m.id IS NOT NULL AND m.revoked_at IS NULL))`, digest[:], kind, now.UnixMilli()).
		Scan(&device.id, &device.memberID, &device.workerID, &device.role, &device.expires)
	if errors.Is(err, sql.ErrNoRows) {
		err = errHubCredential
	}
	return device, err
}

// renewHubDevice extends live terminals and workers near expiry while retaining
// the OS-stored credential. The observed expiry is a compare-and-swap guard.
func renewHubDevice(ctx context.Context, db *sql.DB, device hubDevice, now time.Time) error {
	if device.expires > now.Add(deviceRenewalWindow).UnixMilli() {
		return nil
	}
	_, err := db.ExecContext(ctx, `UPDATE hub_auth_devices SET expires_at=?
 WHERE id=? AND kind IN ('cli','worker') AND revoked_at IS NULL AND expires_at=? AND expires_at>?`,
		now.Add(deviceLifetime).UnixMilli(), device.id, device.expires, now.UnixMilli())
	return err
}

func revokeHubDevice(ctx context.Context, db *sql.DB, id string, now time.Time) error {
	_, err := db.ExecContext(ctx, "UPDATE hub_auth_devices SET revoked_at = ? WHERE id = ? AND revoked_at IS NULL", now.UnixMilli(), id)
	return err
}

// rotateHubDevice replaces an active credential without changing its device ID,
// membership, worker binding, or expiry. Only one concurrent exchange succeeds.
func rotateHubDevice(ctx context.Context, db *sql.DB, current string, kind hubDeviceKind, now time.Time) (string, error) {
	if len(current) != base64.RawURLEncoding.EncodedLen(32) {
		return "", errHubCredential
	}
	secret, digest, err := newHubCredential()
	if err != nil {
		return "", err
	}
	old := sha256.Sum256([]byte(current))
	var id string
	err = db.QueryRowContext(ctx, `
		UPDATE hub_auth_devices AS d SET digest = ?
		WHERE d.digest = ? AND d.kind = ? AND d.revoked_at IS NULL AND d.expires_at > ?
		AND (d.member_id IS NULL OR EXISTS (
			SELECT 1 FROM hub_auth_members m WHERE m.id = d.member_id AND m.revoked_at IS NULL
		))
		RETURNING id`, digest[:], old[:], kind, now.UnixMilli()).Scan(&id)
	if errors.Is(err, sql.ErrNoRows) {
		err = errHubCredential
	}
	if err != nil {
		return "", err
	}
	return secret, nil
}

func issueWorkerInvitation(ctx context.Context, db *sql.DB, endpoint string, now time.Time) (workerInvitation, error) {
	secret, digest, err := newHubCredential()
	if err != nil {
		return workerInvitation{}, err
	}
	invite := workerInvitation{id: domain.NewUUID(), secret: secret, expiresAt: now.Add(invitationLifetime)}
	_, err = db.ExecContext(ctx, "INSERT INTO hub_auth_worker_invites (id, digest, expires_at, endpoint) VALUES (?, ?, ?, ?)", invite.id, digest[:], invite.expiresAt.UnixMilli(), endpoint)
	if err != nil {
		return workerInvitation{}, err
	}
	return invite, nil
}

func revokeWorkerInvitation(ctx context.Context, db *sql.DB, id string, now time.Time) error {
	_, err := db.ExecContext(ctx, "UPDATE hub_auth_worker_invites SET revoked_at = ? WHERE id = ? AND revoked_at IS NULL AND used_at IS NULL", now.UnixMilli(), id)
	return err
}

func enrollWorker(ctx context.Context, db *sql.DB, invitation, name string, now time.Time) (hubDevice, string, error) {
	name = strings.TrimSpace(name)
	if name == "" || len(name) > 120 {
		return hubDevice{}, "", errors.New("worker name must contain 1 to 120 bytes")
	}
	if len(invitation) != base64.RawURLEncoding.EncodedLen(32) {
		return hubDevice{}, "", errHubCredential
	}
	secret, digest, err := newHubCredential()
	if err != nil {
		return hubDevice{}, "", err
	}
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return hubDevice{}, "", err
	}
	defer tx.Rollback()
	inviteDigest := sha256.Sum256([]byte(invitation))
	var endpoint string
	timestamp := now.UnixMilli()
	err = tx.QueryRowContext(ctx, `
 UPDATE hub_auth_worker_invites SET used_at = ?
 WHERE digest = ? AND used_at IS NULL AND revoked_at IS NULL AND expires_at > ? AND endpoint <> ''
 RETURNING endpoint`, timestamp, inviteDigest[:], timestamp).Scan(&endpoint)
	if errors.Is(err, sql.ErrNoRows) {
		return hubDevice{}, "", errHubCredential
	}
	if err != nil {
		return hubDevice{}, "", err
	}
	device := hubDevice{id: domain.NewUUID(), workerID: domain.NewUUID(), expires: now.Add(deviceLifetime).UnixMilli()}
	if _, err := tx.ExecContext(ctx, "INSERT INTO hub_auth_workers (id, name, enrolled_at, endpoint) VALUES (?, ?, ?, ?)", device.workerID, name, timestamp, endpoint); err != nil {
		return hubDevice{}, "", err
	}
	if _, err := tx.ExecContext(ctx, `
 INSERT INTO hub_auth_devices (id, kind, label, worker_id, digest, created_at, expires_at)
 VALUES (?, 'worker', ?, ?, ?, ?, ?)`, device.id, name, device.workerID, digest[:], timestamp, now.Add(deviceLifetime).UnixMilli()); err != nil {
		return hubDevice{}, "", err
	}
	if err := tx.Commit(); err != nil {
		return hubDevice{}, "", err
	}
	return device, secret, nil
}

func newHubCredential() (string, [sha256.Size]byte, error) {
	var raw [32]byte
	if _, err := rand.Read(raw[:]); err != nil {
		return "", [sha256.Size]byte{}, fmt.Errorf("generate Hub credential: %w", err)
	}
	secret := base64.RawURLEncoding.EncodeToString(raw[:])
	return secret, sha256.Sum256([]byte(secret)), nil
}
