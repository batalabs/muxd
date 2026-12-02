// Copyright (c) 2026 muxd.sh by Bata Labs
// SPDX-License-Identifier: MIT

package store

import (
	"context"
	"database/sql"
	"fmt"
)

// Older worker tables may predate columns used by the session migration and
// current worker queries. Add those columns before reading or copying rows.
func (s *Store) ensureWorkerColumns() error {
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	for _, column := range []struct {
		name, declaration string
	}{
		{"channels", "TEXT NOT NULL DEFAULT '[]'"},
		{"scope", "TEXT NOT NULL DEFAULT '{}'"},
		{"node_id", "TEXT NOT NULL DEFAULT ''"},
		{"webhook_secret", "TEXT NOT NULL DEFAULT ''"},
		{"channel_config", "TEXT NOT NULL DEFAULT '{}'"},
	} {
		var exists int
		if err := tx.QueryRow("SELECT count(*) FROM pragma_table_info('workers') WHERE name = ?", column.name).Scan(&exists); err != nil {
			return fmt.Errorf("check worker column %s: %w", column.name, err)
		}
		if exists == 0 {
			if _, err := tx.Exec("ALTER TABLE workers ADD COLUMN " + column.name + " " + column.declaration); err != nil {
				return fmt.Errorf("add worker column %s: %w", column.name, err)
			}
		}
	}
	return tx.Commit()
}

// migrateWorkerSessionNullability preserves workers without assigned sessions.
// A worker session ID may belong to a remotely connected daemon.
func (s *Store) migrateWorkerSessionNullability() (result error) {
	ctx := context.Background()
	conn, err := s.db.Conn(ctx)
	if err != nil {
		return err
	}
	defer conn.Close()
	var notNull, foreignKeys int
	if err := conn.QueryRowContext(ctx, "SELECT [notnull] FROM pragma_table_info('workers') WHERE name = 'session_id'").Scan(&notNull); err != nil {
		return err
	}
	if notNull == 0 {
		return nil
	}
	if err := conn.QueryRowContext(ctx, "PRAGMA foreign_keys").Scan(&foreignKeys); err != nil {
		return err
	}
	if foreignKeys != 0 {
		if _, err := conn.ExecContext(ctx, "PRAGMA foreign_keys = OFF"); err != nil {
			return err
		}
		defer func() {
			_, err := conn.ExecContext(ctx, "PRAGMA foreign_keys = ON")
			if result == nil {
				result = err
			}
		}()
	}

	tx, err := conn.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var originalViolations map[workerMigrationViolation]int
	if foreignKeys != 0 {
		// Historical orphaned rows outside the worker schema should survive this
		// migration. Compare violations so the rebuild cannot introduce any.
		originalViolations, err = workerMigrationViolations(ctx, tx)
		if err != nil {
			return fmt.Errorf("check legacy foreign keys: %w", err)
		}
	}
	rows, err := tx.QueryContext(ctx, "SELECT sql FROM sqlite_schema WHERE tbl_name = 'workers' AND type IN ('index', 'trigger') AND sql IS NOT NULL")
	if err != nil {
		return err
	}
	var definitions []string
	for rows.Next() {
		var definition string
		if err := rows.Scan(&definition); err != nil {
			rows.Close()
			return err
		}
		definitions = append(definitions, definition)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return err
	}
	_, err = tx.ExecContext(ctx, ""+
		"CREATE TABLE muxd_workers_new ("+
		"id TEXT PRIMARY KEY, name TEXT NOT NULL, role TEXT NOT NULL, persona TEXT NOT NULL DEFAULT '',"+
		"session_id TEXT, node_id TEXT NOT NULL DEFAULT '',"+
		"triggers TEXT NOT NULL DEFAULT '[]', tool_scope TEXT NOT NULL DEFAULT '[]',"+
		"review_mode TEXT NOT NULL DEFAULT 'always', status TEXT NOT NULL DEFAULT 'idle',"+
		"webhook_secret TEXT NOT NULL DEFAULT '', channel_config TEXT NOT NULL DEFAULT '{}',"+
		"created_at TEXT NOT NULL DEFAULT (datetime('now')), updated_at TEXT NOT NULL DEFAULT (datetime('now')),"+
		"channels TEXT NOT NULL DEFAULT '[]', scope TEXT NOT NULL DEFAULT '{}');"+
		"INSERT INTO muxd_workers_new (id, name, role, persona, session_id, node_id, triggers, tool_scope,"+
		"review_mode, status, webhook_secret, channel_config, created_at, updated_at, channels, scope) "+
		"SELECT id, name, role, persona, NULLIF(session_id, ''), node_id, triggers, tool_scope,"+
		"review_mode, status, webhook_secret, channel_config, created_at, updated_at, channels, scope FROM workers;"+
		"DROP TABLE workers; ALTER TABLE muxd_workers_new RENAME TO workers;")
	if err != nil {
		return fmt.Errorf("migrate worker sessions: %w", err)
	}
	for _, definition := range definitions {
		if _, err := tx.ExecContext(ctx, definition); err != nil {
			return fmt.Errorf("restore worker schema: %w", err)
		}
	}
	if foreignKeys != 0 {
		violations, err := workerMigrationViolations(ctx, tx)
		if err != nil {
			return fmt.Errorf("check migrated foreign keys: %w", err)
		}
		for violation, count := range violations {
			if count > originalViolations[violation] {
				return fmt.Errorf("worker migration introduced a foreign-key violation in %s (references %s)", violation.table, violation.parent)
			}
		}
	}
	return tx.Commit()
}

type workerMigrationViolation struct {
	table, parent string
	rowID         sql.NullInt64
	keyID         int
}

func workerMigrationViolations(ctx context.Context, tx *sql.Tx) (map[workerMigrationViolation]int, error) {
	rows, err := tx.QueryContext(ctx, "PRAGMA foreign_key_check")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	violations := make(map[workerMigrationViolation]int)
	for rows.Next() {
		var v workerMigrationViolation
		if err := rows.Scan(&v.table, &v.rowID, &v.parent, &v.keyID); err != nil {
			return nil, err
		}
		violations[v]++
	}
	return violations, rows.Err()
}
