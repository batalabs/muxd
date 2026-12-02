// Copyright (c) 2026 muxd.sh by Bata Labs
// SPDX-License-Identifier: MIT

package hub

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"
)

// IssuePasswordReset creates a one-time reset link for a password account.
// It backs `muxd hub reset-password`, which runs on the Hub's own computer, so
// an owner who forgot their password can recover without another owner.
func IssuePasswordReset(ctx context.Context, db *sql.DB, origin, username string, now time.Time) (string, time.Time, error) {
	if err := migrateHubIdentity(db); err != nil {
		return "", time.Time{}, fmt.Errorf("preparing the Hub database: %w", err)
	}
	name, err := normalizeUsername(username)
	if err != nil {
		return "", time.Time{}, fmt.Errorf("%q is not a valid username: %w", username, err)
	}
	account, err := lookupPasswordAccount(ctx, db, name)
	if errors.Is(err, errHubCredential) {
		return "", time.Time{}, fmt.Errorf("this Hub has no password account named %q", name)
	}
	if err != nil {
		return "", time.Time{}, fmt.Errorf("looking up %q: %w", name, err)
	}
	if account.revoked {
		return "", time.Time{}, fmt.Errorf("%q was removed from this Hub; readmit them on the Members page first", name)
	}
	link, err := issueMemberLink(ctx, db, "reset", account.memberID, now)
	if err != nil {
		return "", time.Time{}, fmt.Errorf("creating a reset link for %q: %w", name, err)
	}
	return strings.TrimRight(origin, "/") + "/reset/" + link.secret, link.expiresAt, nil
}
