// Copyright (c) 2026 muxd.sh by Bata Labs
// SPDX-License-Identifier: MIT

package hub

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
)

// Hub account roles stored in hub_auth_members.role. There is exactly one
// owner; admins have every owner permission except changing roles and
// managing other admins; members use only the workers granted to them.
const (
	roleOwner  = "owner"
	roleAdmin  = "admin"
	roleMember = "member"
)

// administratorRolesSQL is canAdminister for SQL: use it as `role IN ` +
// administratorRolesSQL. TestAdministratorRolesSQLMatchesCanAdminister keeps
// the two in step.
const administratorRolesSQL = "('owner','admin')"

// memberTableSQL defines hub_auth_members after its name.
const memberTableSQL = ` (
  id TEXT PRIMARY KEY,
  issuer TEXT NOT NULL,
  subject TEXT NOT NULL,
  role TEXT NOT NULL CHECK (role IN ('owner', 'admin', 'member')),
  revoked_at INTEGER,
  UNIQUE (issuer, subject)
 )`

var (
	errMemberRole = errors.New("the member's role was not changed")
	// errAdministratorGrant refuses a worker grant to an owner or admin, who
	// already use every worker.
	errAdministratorGrant = errors.New("owners and admins already use every worker")
)

// canAdminister reports whether role may use the owner's dashboard: every
// worker, session, agent, log and setting, Worker access, Members and Hosted
// models.
func canAdminister(role string) bool {
	return role == roleOwner || role == roleAdmin
}

// canManageMember reports whether actor may remove, readmit or reset the
// password of an account with role target. Nobody manages the owner through
// the dashboard, and only the owner manages admins.
func canManageMember(actor, target string) bool {
	switch target {
	case roleMember:
		return canAdminister(actor)
	case roleAdmin:
		return actor == roleOwner
	}
	return false
}

// canChangeRoles reports whether actor may make a member an admin or an admin
// a member.
func canChangeRoles(actor string) bool {
	return actor == roleOwner
}

func validMemberRole(role string) bool {
	return role == roleOwner || role == roleAdmin || role == roleMember
}

// setMemberRole moves an active account of issuer from one role to the other.
// Only admin and member are accepted, so the owner is never changed. It fails
// with errMemberRole when the account is not active with role from.
func setMemberRole(ctx context.Context, db *sql.DB, issuer, id, from, to string) error {
	if from == to || (from != roleAdmin && from != roleMember) || (to != roleAdmin && to != roleMember) {
		return fmt.Errorf("changing %s to %s: %w", from, to, errMemberRole)
	}
	result, err := db.ExecContext(ctx, `UPDATE hub_auth_members SET role=?
 WHERE id=? AND issuer=? AND role=? AND revoked_at IS NULL`, to, id, issuer, from)
	if err != nil {
		return fmt.Errorf("changing member role: %w", err)
	}
	changed, err := result.RowsAffected()
	if err != nil {
		return fmt.Errorf("changing member role: %w", err)
	}
	if changed != 1 {
		return errMemberRole
	}
	return nil
}

// migrateMemberRoles rebuilds hub_auth_members when its CHECK constraint
// predates the admin role. SQLite cannot alter a CHECK constraint, so this
// follows SQLite's table rebuild procedure on one connection: foreign keys
// off, then in one transaction create the new table, copy every row, drop the
// old table, rename, recreate its indexes and triggers, and verify foreign
// keys before committing. Rows in other tables keep their member IDs.
func migrateMemberRoles(db *sql.DB) error {
	ctx := context.Background()
	conn, err := db.Conn(ctx)
	if err != nil {
		return fmt.Errorf("opening connection for member roles: %w", err)
	}
	defer conn.Close()
	var ddl string
	if err := conn.QueryRowContext(ctx, "SELECT sql FROM sqlite_master WHERE type='table' AND name='hub_auth_members'").Scan(&ddl); err != nil {
		return fmt.Errorf("reading hub_auth_members schema: %w", err)
	}
	if strings.Contains(ddl, "'admin'") {
		return nil
	}
	var foreignKeys int
	if err := conn.QueryRowContext(ctx, "PRAGMA foreign_keys").Scan(&foreignKeys); err != nil {
		return fmt.Errorf("reading foreign key setting: %w", err)
	}
	// The pragma is a no-op inside a transaction, so it is set around it.
	if _, err := conn.ExecContext(ctx, "PRAGMA foreign_keys=OFF"); err != nil {
		return fmt.Errorf("disabling foreign keys: %w", err)
	}
	defer func() {
		if foreignKeys != 0 {
			_, _ = conn.ExecContext(ctx, "PRAGMA foreign_keys=ON")
		}
	}()
	tx, err := conn.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("starting member role migration: %w", err)
	}
	defer tx.Rollback()
	if err := rebuildMemberTable(ctx, tx); err != nil {
		return fmt.Errorf("adding the admin role to hub_auth_members: %w", err)
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("committing member role migration: %w", err)
	}
	return nil
}

func rebuildMemberTable(ctx context.Context, tx *sql.Tx) error {
	rows, err := tx.QueryContext(ctx, `SELECT sql FROM sqlite_master
 WHERE tbl_name='hub_auth_members' AND type IN ('index','trigger') AND sql IS NOT NULL ORDER BY type, name`)
	if err != nil {
		return err
	}
	var dependents []string
	for rows.Next() {
		var statement string
		if err := rows.Scan(&statement); err != nil {
			rows.Close()
			return err
		}
		dependents = append(dependents, statement)
	}
	if err := rows.Close(); err != nil {
		return err
	}
	steps := []string{
		"CREATE TABLE hub_auth_members_rebuild" + memberTableSQL,
		`INSERT INTO hub_auth_members_rebuild (id, issuer, subject, role, revoked_at)
 SELECT id, issuer, subject, role, revoked_at FROM hub_auth_members`,
		"DROP TABLE hub_auth_members",
		"ALTER TABLE hub_auth_members_rebuild RENAME TO hub_auth_members",
	}
	for _, statement := range append(steps, dependents...) {
		if _, err := tx.ExecContext(ctx, statement); err != nil {
			return err
		}
	}
	check, err := tx.QueryContext(ctx, "PRAGMA foreign_key_check")
	if err != nil {
		return err
	}
	defer check.Close()
	if check.Next() {
		return errors.New("foreign key check failed after rebuilding hub_auth_members")
	}
	return check.Err()
}
