// Copyright (c) 2026 muxd.sh by Bata Labs
// SPDX-License-Identifier: MIT

package hub

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/base32"
	"encoding/base64"
	"errors"
	"strings"
	"time"

	"github.com/batalabs/muxd/internal/domain"
)

const cliGrantLifetime = 5 * time.Minute
const cliPollInterval = 5 * time.Second

// Pending terminal sign-ins are capped Hub-wide and per client address, so
// one client cannot use up the Hub-wide cap. A grant stops counting once it
// is claimed or expires.
const (
	cliGrantsPending   = 128
	cliGrantsPerClient = 8
)

var (
	errCLIPending      = errors.New("awaiting browser approval")
	errCLIPollInterval = errors.New("wait before polling again")
	errCLIGrantLimit   = errors.New("too many pending terminal sign-ins")
	errCLIClientLimit  = errors.New("too many pending terminal sign-ins from this address")
)

type cliGrant struct {
	deviceCode string
	userCode   string
}

// beginCLIGrant starts a terminal sign-in for the client named by clientKey.
func beginCLIGrant(ctx context.Context, db *sql.DB, label, client string, now time.Time) (cliGrant, error) {
	label = strings.TrimSpace(label)
	if label == "" || len(label) > 120 {
		return cliGrant{}, errors.New("terminal name must contain 1 to 120 bytes")
	}
	secret, digest, err := newHubCredential()
	if err != nil {
		return cliGrant{}, err
	}
	var raw [7]byte
	if _, err := rand.Read(raw[:]); err != nil {
		return cliGrant{}, err
	}
	userCode := base32.NewEncoding("23456789ABCDEFGHJKLMNPQRSTUVWXYZ").WithPadding(base32.NoPadding).EncodeToString(raw[:])
	userDigest := sha256.Sum256([]byte(userCode))
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return cliGrant{}, err
	}
	defer tx.Rollback()
	if _, err := tx.ExecContext(ctx, "DELETE FROM hub_auth_cli_grants WHERE expires_at <= ?", now.UnixMilli()); err != nil {
		return cliGrant{}, err
	}
	clientDigest := sha256.Sum256([]byte(client))
	var pending, fromClient int
	err = tx.QueryRowContext(ctx, `SELECT count(*), count(CASE WHEN client_digest = ? THEN 1 END)
 FROM hub_auth_cli_grants WHERE used_at IS NULL`, clientDigest[:]).Scan(&pending, &fromClient)
	if err != nil {
		return cliGrant{}, err
	}
	if fromClient >= cliGrantsPerClient {
		return cliGrant{}, errCLIClientLimit
	}
	if pending >= cliGrantsPending {
		return cliGrant{}, errCLIGrantLimit
	}
	if _, err := tx.ExecContext(ctx, `
 INSERT INTO hub_auth_cli_grants (device_digest, user_digest, label, expires_at, next_poll, client_digest)
 VALUES (?, ?, ?, ?, ?, ?)`, digest[:], userDigest[:], label, now.Add(cliGrantLifetime).UnixMilli(),
		now.Add(cliPollInterval).UnixMilli(), clientDigest[:]); err != nil {
		return cliGrant{}, err
	}
	if err := tx.Commit(); err != nil {
		return cliGrant{}, err
	}
	return cliGrant{deviceCode: secret, userCode: userCode[:6] + "-" + userCode[6:]}, nil
}

func digestCLIUserCode(code string) [sha256.Size]byte {
	return sha256.Sum256([]byte(strings.ToUpper(strings.ReplaceAll(strings.TrimSpace(code), "-", ""))))
}

func cliGrantLabel(ctx context.Context, db *sql.DB, code string, now time.Time) (string, error) {
	digest := digestCLIUserCode(code)
	var label string
	err := db.QueryRowContext(ctx, `
 SELECT label FROM hub_auth_cli_grants WHERE user_digest = ? AND expires_at > ?
 AND approved_member IS NULL AND used_at IS NULL`, digest[:], now.UnixMilli()).Scan(&label)
	if errors.Is(err, sql.ErrNoRows) {
		err = errHubCredential
	}
	return label, err
}

func approveCLIGrant(ctx context.Context, db *sql.DB, code, memberID string, now time.Time) error {
	digest := digestCLIUserCode(code)
	var approved string
	err := db.QueryRowContext(ctx, `
 UPDATE hub_auth_cli_grants SET approved_member = ?
 WHERE user_digest = ? AND expires_at > ? AND approved_member IS NULL AND used_at IS NULL
 AND EXISTS (SELECT 1 FROM hub_auth_members WHERE id = ? AND revoked_at IS NULL)
 RETURNING approved_member`, memberID, digest[:], now.UnixMilli(), memberID).Scan(&approved)
	if errors.Is(err, sql.ErrNoRows) {
		return errHubCredential
	}
	return err
}

func claimCLIGrant(ctx context.Context, db *sql.DB, code string, now time.Time) (string, error) {
	if len(code) != base64.RawURLEncoding.EncodedLen(32) {
		return "", errHubCredential
	}
	digest := sha256.Sum256([]byte(code))
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return "", err
	}
	defer tx.Rollback()
	timestamp := now.UnixMilli()
	var member, label string
	err = tx.QueryRowContext(ctx, `
 UPDATE hub_auth_cli_grants SET next_poll = ?
 WHERE device_digest = ? AND expires_at > ? AND used_at IS NULL AND next_poll <= ?
 RETURNING coalesce(approved_member, ''),label`, now.Add(cliPollInterval).UnixMilli(), digest[:], timestamp, timestamp).Scan(&member, &label)
	if errors.Is(err, sql.ErrNoRows) {
		var active int
		if err := tx.QueryRowContext(ctx, `SELECT count(*) FROM hub_auth_cli_grants
  WHERE device_digest = ? AND expires_at > ? AND used_at IS NULL`, digest[:], timestamp).Scan(&active); err != nil {
			return "", err
		}
		if active > 0 {
			return "", errCLIPollInterval
		}
		return "", errHubCredential
	}
	if err != nil {
		return "", err
	}
	if member == "" {
		if err := tx.Commit(); err != nil {
			return "", err
		}
		return "", errCLIPending
	}
	secret, credentialDigest, err := newHubCredential()
	if err != nil {
		return "", err
	}
	var id string
	err = tx.QueryRowContext(ctx, `
 INSERT INTO hub_auth_devices (id,kind,label,member_id,digest,created_at,expires_at)
 SELECT ?, 'cli', ?, id, ?, ?, ? FROM hub_auth_members WHERE id = ? AND revoked_at IS NULL
 RETURNING id`, domain.NewUUID(), label, credentialDigest[:], timestamp, now.Add(deviceLifetime).UnixMilli(), member).Scan(&id)
	if errors.Is(err, sql.ErrNoRows) {
		return "", errHubCredential
	}
	if err != nil {
		return "", err
	}
	if _, err := tx.ExecContext(ctx, `UPDATE hub_auth_cli_grants SET used_at = ? WHERE device_digest = ?`, timestamp, digest[:]); err != nil {
		return "", err
	}
	if err := tx.Commit(); err != nil {
		return "", err
	}
	return secret, nil
}
