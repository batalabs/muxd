// Copyright (c) 2026 muxd.sh by Bata Labs
// SPDX-License-Identifier: MIT

package hub

import (
	"database/sql"
	"fmt"
	"path/filepath"
	"time"

	"github.com/batalabs/muxd/internal/config"

	_ "modernc.org/sqlite"
)

// OpenHubStore opens (or creates) the hub SQLite database.
// Uses hub.db in the muxd data directory, separate from the agent store.
func OpenHubStore() (*sql.DB, error) {
	dir, err := config.DataDir()
	if err != nil {
		return nil, fmt.Errorf("data dir: %w", err)
	}
	dsn := filepath.Join(dir, "hub.db")

	db, err := sql.Open("sqlite", dsn+"?_pragma=journal_mode(wal)&_pragma=foreign_keys(1)&_pragma=busy_timeout(5000)")
	if err != nil {
		return nil, fmt.Errorf("open hub db: %w", err)
	}
	db.SetMaxOpenConns(1)
	db.SetConnMaxLifetime(5 * time.Minute)
	if err := db.Ping(); err != nil {
		db.Close()
		return nil, fmt.Errorf("ping hub db: %w", err)
	}
	if err := migrateHub(db); err != nil {
		db.Close()
		return nil, fmt.Errorf("migrate hub: %w", err)
	}
	return db, nil
}

func migrateHub(db *sql.DB) error {
	_, err := db.Exec(`
		CREATE TABLE IF NOT EXISTS nodes (
			id TEXT PRIMARY KEY,
			name TEXT NOT NULL DEFAULT '',
			host TEXT NOT NULL,
			port INTEGER NOT NULL,
			token TEXT NOT NULL,
			version TEXT NOT NULL DEFAULT '',
			status TEXT NOT NULL DEFAULT 'online',
			registered_at TEXT NOT NULL DEFAULT (datetime('now')),
			last_seen_at TEXT NOT NULL DEFAULT (datetime('now'))
		);
		CREATE TABLE IF NOT EXISTS hub_logs (
			id TEXT PRIMARY KEY,
			node_id TEXT NOT NULL,
			level TEXT NOT NULL DEFAULT 'info',
			message TEXT NOT NULL,
			created_at TEXT NOT NULL DEFAULT (datetime('now'))
		);
		CREATE TABLE IF NOT EXISTS memory (
			key TEXT PRIMARY KEY,
			value TEXT NOT NULL,
			updated_at TEXT NOT NULL DEFAULT (datetime('now'))
		);
		CREATE TABLE IF NOT EXISTS settings (
			key TEXT PRIMARY KEY,
			value TEXT NOT NULL
		);
		CREATE TABLE IF NOT EXISTS sessions (
			id TEXT PRIMARY KEY,
			project_path TEXT NOT NULL DEFAULT '',
			title TEXT NOT NULL DEFAULT '',
			model TEXT NOT NULL DEFAULT '',
			created_at TEXT NOT NULL DEFAULT (datetime('now')),
			updated_at TEXT NOT NULL DEFAULT (datetime('now'))
		);
		CREATE TABLE IF NOT EXISTS workers (
			id TEXT PRIMARY KEY,
			name TEXT NOT NULL,
			role TEXT NOT NULL,
			persona TEXT NOT NULL DEFAULT '',
			session_id TEXT,
			node_id TEXT NOT NULL DEFAULT '',
			channels TEXT NOT NULL DEFAULT '[]',
			triggers TEXT NOT NULL DEFAULT '[]',
			tool_scope TEXT NOT NULL DEFAULT '[]',
			scope TEXT NOT NULL DEFAULT '{}',
			review_mode TEXT NOT NULL DEFAULT 'auto',
			status TEXT NOT NULL DEFAULT 'idle',
			webhook_secret TEXT NOT NULL DEFAULT '',
			channel_config TEXT NOT NULL DEFAULT '{}',
			created_at TEXT NOT NULL DEFAULT (datetime('now')),
			updated_at TEXT NOT NULL DEFAULT (datetime('now'))
		);
		CREATE TABLE IF NOT EXISTS worker_activity (
			id TEXT PRIMARY KEY,
			worker_id TEXT NOT NULL REFERENCES workers(id) ON DELETE CASCADE,
			kind TEXT NOT NULL,
			content TEXT NOT NULL DEFAULT '',
			status TEXT NOT NULL DEFAULT 'pending',
			metadata TEXT NOT NULL DEFAULT '{}',
			created_at TEXT NOT NULL DEFAULT (datetime('now')),
			updated_at TEXT NOT NULL DEFAULT (datetime('now'))
		);
	`)

	if err != nil {
		return err
	}
	for _, column := range []struct{ name, definition string }{
		{"instance_id", "TEXT NOT NULL DEFAULT ''"},
		{"engines_json", "TEXT NOT NULL DEFAULT '[]'"},
		{"endpoint", "TEXT NOT NULL DEFAULT ''"},
		{"workspace", "TEXT NOT NULL DEFAULT ''"},
	} {
		var count int
		if err := db.QueryRow("SELECT COUNT(*) FROM pragma_table_info('nodes') WHERE name = ?", column.name).Scan(&count); err != nil {
			return err
		}
		if count == 0 {
			if _, err := db.Exec("ALTER TABLE nodes ADD COLUMN " + column.name + " " + column.definition); err != nil {
				return err
			}
		}
	}

	// Safe column additions (idempotent)
	// Add channel_config column if it doesn't exist
	{
		var ccExists int
		_ = db.QueryRow(`SELECT COUNT(*) FROM pragma_table_info('workers') WHERE name='channel_config'`).Scan(&ccExists)
		if ccExists == 0 {
			db.Exec(`ALTER TABLE workers ADD COLUMN channel_config TEXT NOT NULL DEFAULT '{}'`)
		}
	}

	// Add node_id column if it doesn't exist
	{
		var nidExists int
		_ = db.QueryRow(`SELECT COUNT(*) FROM pragma_table_info('workers') WHERE name='node_id'`).Scan(&nidExists)
		if nidExists == 0 {
			db.Exec(`ALTER TABLE workers ADD COLUMN node_id TEXT NOT NULL DEFAULT ''`)
		}
	}

	return migrateHubIdentity(db)
}
