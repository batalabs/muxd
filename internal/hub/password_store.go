// Copyright (c) 2026 muxd.sh by Bata Labs
// SPDX-License-Identifier: MIT

package hub

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/base64"
	"errors"
	"fmt"
	"time"

	"github.com/batalabs/muxd/internal/domain"
)

const (
	memberInviteLifetime  = 7 * 24 * time.Hour
	passwordResetLifetime = 24 * time.Hour
)

var (
	errUsernameTaken = formError("That username is already taken.")
	errOwnerExists   = errors.New("the Hub already has an owner")
)

type memberLink struct {
	id        string
	secret    string
	expiresAt time.Time
}

type passwordAccount struct {
	memberID string
	hash     string
	revoked  bool
}

// hubOwnerState reports whether any owner row exists and whether one of the
// active owners has a password.
func hubOwnerState(ctx context.Context, db *sql.DB) (anyOwner, passwordOwner bool, err error) {
	err = db.QueryRowContext(ctx, `SELECT
 EXISTS (SELECT 1 FROM hub_auth_members WHERE role='owner'),
 EXISTS (SELECT 1 FROM hub_auth_members m JOIN hub_auth_passwords p ON p.member_id=m.id
  WHERE m.role='owner' AND m.issuer=? AND m.revoked_at IS NULL)`, passwordIssuer).Scan(&anyOwner, &passwordOwner)
	return anyOwner, passwordOwner, err
}

// insertPasswordMember adds a member and its password inside tx.
func insertPasswordMember(ctx context.Context, tx *sql.Tx, username, role, hash string, now time.Time) (string, error) {
	id := domain.NewUUID()
	result, err := tx.ExecContext(ctx, `INSERT INTO hub_auth_members (id, issuer, subject, role) VALUES (?, ?, ?, ?)
 ON CONFLICT (issuer, subject) DO NOTHING`, id, passwordIssuer, username, role)
	if err != nil {
		return "", fmt.Errorf("adding member: %w", err)
	}
	if n, err := result.RowsAffected(); err != nil || n == 0 {
		if err != nil {
			return "", fmt.Errorf("adding member: %w", err)
		}
		return "", errUsernameTaken
	}
	if _, err := tx.ExecContext(ctx, "INSERT INTO hub_auth_passwords (member_id, hash, updated_at) VALUES (?, ?, ?)",
		id, hash, now.UnixMilli()); err != nil {
		return "", fmt.Errorf("storing password: %w", err)
	}
	return id, nil
}

// createPasswordOwner creates the first owner. It fails with errOwnerExists
// when any owner row already exists.
func createPasswordOwner(ctx context.Context, db *sql.DB, username, hash string, now time.Time) (string, error) {
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return "", err
	}
	defer tx.Rollback()
	var exists bool
	if err := tx.QueryRowContext(ctx, "SELECT EXISTS (SELECT 1 FROM hub_auth_members WHERE role='owner')").Scan(&exists); err != nil {
		return "", err
	}
	if exists {
		return "", errOwnerExists
	}
	id, err := insertPasswordMember(ctx, tx, username, roleOwner, hash, now)
	if err != nil {
		return "", err
	}
	return id, tx.Commit()
}

// lookupPasswordAccount finds a password account by its lowercase username.
func lookupPasswordAccount(ctx context.Context, db *sql.DB, username string) (passwordAccount, error) {
	var account passwordAccount
	err := db.QueryRowContext(ctx, `SELECT m.id, p.hash, m.revoked_at IS NOT NULL
 FROM hub_auth_members m JOIN hub_auth_passwords p ON p.member_id = m.id
 WHERE m.issuer = ? AND m.subject = ?`, passwordIssuer, username).Scan(&account.memberID, &account.hash, &account.revoked)
	if errors.Is(err, sql.ErrNoRows) {
		err = errHubCredential
	}
	return account, err
}

// passwordAccountByID returns the username and hash of an active password member.
func passwordAccountByID(ctx context.Context, db *sql.DB, memberID string) (string, string, error) {
	var username, hash string
	err := db.QueryRowContext(ctx, `SELECT m.subject, p.hash
 FROM hub_auth_members m JOIN hub_auth_passwords p ON p.member_id = m.id
 WHERE m.id = ? AND m.issuer = ? AND m.revoked_at IS NULL`, memberID, passwordIssuer).Scan(&username, &hash)
	if errors.Is(err, sql.ErrNoRows) {
		err = errHubCredential
	}
	return username, hash, err
}

// issueMemberLink stores a new invite (memberID empty) or reset link. Only the
// SHA-256 digest of the secret is kept.
func issueMemberLink(ctx context.Context, db *sql.DB, kind, memberID string, now time.Time) (memberLink, error) {
	lifetime := memberInviteLifetime
	var member any
	switch kind {
	case "invite":
	case "reset":
		lifetime, member = passwordResetLifetime, memberID
	default:
		return memberLink{}, errors.New("unknown member link kind")
	}
	secret, digest, err := newHubCredential()
	if err != nil {
		return memberLink{}, err
	}
	link := memberLink{id: domain.NewUUID(), secret: secret, expiresAt: now.Add(lifetime)}
	if kind == "reset" {
		// Only active password accounts can receive a reset link.
		result, err := db.ExecContext(ctx, `INSERT INTO hub_auth_member_invites (id, digest, kind, member_id, created_at, expires_at)
 SELECT ?, ?, 'reset', id, ?, ? FROM hub_auth_members WHERE id = ? AND issuer = ? AND revoked_at IS NULL`,
			link.id, digest[:], now.UnixMilli(), link.expiresAt.UnixMilli(), member, passwordIssuer)
		if err != nil {
			return memberLink{}, err
		}
		if n, err := result.RowsAffected(); err != nil || n == 0 {
			return memberLink{}, errHubCredential
		}
		return link, nil
	}
	_, err = db.ExecContext(ctx, `INSERT INTO hub_auth_member_invites (id, digest, kind, created_at, expires_at)
 VALUES (?, ?, 'invite', ?, ?)`, link.id, digest[:], now.UnixMilli(), link.expiresAt.UnixMilli())
	if err != nil {
		return memberLink{}, err
	}
	return link, nil
}

func memberLinkDigest(secret string) ([]byte, bool) {
	if len(secret) != base64.RawURLEncoding.EncodedLen(32) {
		return nil, false
	}
	digest := sha256.Sum256([]byte(secret))
	return digest[:], true
}

// memberLinkValid reports whether a link of kind is usable now, without using it.
func memberLinkValid(ctx context.Context, db *sql.DB, secret, kind string, now time.Time) (bool, error) {
	digest, ok := memberLinkDigest(secret)
	if !ok {
		return false, nil
	}
	var valid bool
	err := db.QueryRowContext(ctx, `SELECT EXISTS (SELECT 1 FROM hub_auth_member_invites i
 LEFT JOIN hub_auth_members m ON m.id = i.member_id
 WHERE i.digest = ? AND i.kind = ? AND i.used_at IS NULL AND i.revoked_at IS NULL AND i.expires_at > ?
 AND (i.member_id IS NULL OR m.revoked_at IS NULL))`, digest, kind, now.UnixMilli()).Scan(&valid)
	return valid, err
}

// resetLinkUsername returns the username a usable reset link belongs to.
func resetLinkUsername(ctx context.Context, db *sql.DB, secret string, now time.Time) (string, error) {
	digest, ok := memberLinkDigest(secret)
	if !ok {
		return "", errHubCredential
	}
	var username string
	err := db.QueryRowContext(ctx, `SELECT m.subject FROM hub_auth_member_invites i
 JOIN hub_auth_members m ON m.id = i.member_id
 WHERE i.digest = ? AND i.kind = 'reset' AND i.used_at IS NULL AND i.revoked_at IS NULL AND i.expires_at > ?
 AND m.revoked_at IS NULL`, digest, now.UnixMilli()).Scan(&username)
	if errors.Is(err, sql.ErrNoRows) {
		err = errHubCredential
	}
	return username, err
}

// consumeMemberLink marks a usable link as used inside tx and returns its member_id.
func consumeMemberLink(ctx context.Context, tx *sql.Tx, secret, kind string, now time.Time) (string, error) {
	digest, ok := memberLinkDigest(secret)
	if !ok {
		return "", errHubCredential
	}
	var member sql.NullString
	err := tx.QueryRowContext(ctx, `UPDATE hub_auth_member_invites SET used_at = ?
 WHERE digest = ? AND kind = ? AND used_at IS NULL AND revoked_at IS NULL AND expires_at > ?
 AND (member_id IS NULL OR EXISTS (SELECT 1 FROM hub_auth_members m WHERE m.id = member_id AND m.revoked_at IS NULL))
 RETURNING member_id`, now.UnixMilli(), digest, kind, now.UnixMilli()).Scan(&member)
	if errors.Is(err, sql.ErrNoRows) {
		return "", errHubCredential
	}
	return member.String, err
}

// joinWithInvite uses an invite link to create a member with a password.
// A taken username rolls back, so the invite stays usable.
func joinWithInvite(ctx context.Context, db *sql.DB, secret, username, hash string, now time.Time) (string, error) {
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return "", err
	}
	defer tx.Rollback()
	if _, err := consumeMemberLink(ctx, tx, secret, "invite", now); err != nil {
		return "", err
	}
	id, err := insertPasswordMember(ctx, tx, username, roleMember, hash, now)
	if err != nil {
		return "", err
	}
	return id, tx.Commit()
}

// revokeMemberSignIns ends every browser session, terminal and pending
// terminal approval of a member, except keepDevice when it is not empty.
func revokeMemberSignIns(ctx context.Context, tx *sql.Tx, memberID, keepDevice string, now time.Time) error {
	timestamp := now.UnixMilli()
	if _, err := tx.ExecContext(ctx, `UPDATE hub_auth_devices SET revoked_at = ?
 WHERE member_id = ? AND id <> ? AND revoked_at IS NULL`, timestamp, memberID, keepDevice); err != nil {
		return fmt.Errorf("revoking devices: %w", err)
	}
	if _, err := tx.ExecContext(ctx, "UPDATE hub_auth_cli_grants SET used_at = ? WHERE approved_member = ? AND used_at IS NULL",
		timestamp, memberID); err != nil {
		return fmt.Errorf("closing terminal approvals: %w", err)
	}
	return nil
}

// resetWithLink sets a new password through a reset link and signs the member
// out everywhere.
func resetWithLink(ctx context.Context, db *sql.DB, secret, hash string, now time.Time) error {
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	memberID, err := consumeMemberLink(ctx, tx, secret, "reset", now)
	if err != nil {
		return err
	}
	if err := setPassword(ctx, tx, memberID, hash, now); err != nil {
		return err
	}
	if err := revokeMemberSignIns(ctx, tx, memberID, "", now); err != nil {
		return err
	}
	return tx.Commit()
}

// changePassword replaces a member's password and revokes every other sign-in
// except the browser session keepDevice.
func changePassword(ctx context.Context, db *sql.DB, memberID, keepDevice, hash string, now time.Time) error {
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err := setPassword(ctx, tx, memberID, hash, now); err != nil {
		return err
	}
	if err := revokeMemberSignIns(ctx, tx, memberID, keepDevice, now); err != nil {
		return err
	}
	return tx.Commit()
}

func setPassword(ctx context.Context, tx *sql.Tx, memberID, hash string, now time.Time) error {
	_, err := tx.ExecContext(ctx, `INSERT INTO hub_auth_passwords (member_id, hash, updated_at) VALUES (?, ?, ?)
 ON CONFLICT (member_id) DO UPDATE SET hash = excluded.hash, updated_at = excluded.updated_at`, memberID, hash, now.UnixMilli())
	if err != nil {
		return fmt.Errorf("storing password: %w", err)
	}
	return nil
}

type pendingInvite struct {
	ID      string
	Expires string
}

// listMemberInvites returns unused, unexpired, unrevoked invite links.
func listMemberInvites(ctx context.Context, db *sql.DB, now time.Time) ([]pendingInvite, error) {
	rows, err := db.QueryContext(ctx, `SELECT id, expires_at FROM hub_auth_member_invites
 WHERE kind = 'invite' AND used_at IS NULL AND revoked_at IS NULL AND expires_at > ? ORDER BY created_at DESC, id`, now.UnixMilli())
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var invites []pendingInvite
	for rows.Next() {
		var invite pendingInvite
		var expires int64
		if err := rows.Scan(&invite.ID, &expires); err != nil {
			return nil, err
		}
		invite.Expires = time.UnixMilli(expires).UTC().Format("2006-01-02 15:04 UTC")
		invites = append(invites, invite)
	}
	return invites, rows.Err()
}

func revokeMemberInvite(ctx context.Context, db *sql.DB, id string, now time.Time) error {
	_, err := db.ExecContext(ctx, `UPDATE hub_auth_member_invites SET revoked_at = ?
 WHERE id = ? AND kind = 'invite' AND used_at IS NULL AND revoked_at IS NULL`, now.UnixMilli(), id)
	return err
}
