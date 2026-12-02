// Copyright (c) 2026 muxd.sh by Bata Labs
// SPDX-License-Identifier: MIT

package store

import (
	"database/sql"
	"fmt"
	"time"

	"github.com/batalabs/muxd/internal/domain"
)

// CreateWorker inserts a new worker and returns it.
func (s *Store) CreateWorker(w *domain.Worker) error {
	_, err := s.db.Exec(`INSERT INTO workers (id, name, role, persona, session_id, node_id, channels, triggers, tool_scope, scope, review_mode, status, webhook_secret, channel_config)
		VALUES (?, ?, ?, ?, NULLIF(?, ''), ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		w.ID, w.Name, w.Role, w.Persona, w.SessionID, w.NodeID,
		w.Channels, w.Triggers, w.ToolScope, w.Scope, w.ReviewMode, w.Status, w.WebhookSecret, w.ChannelConfig)
	return err
}

// GetWorker retrieves a worker by ID.
func (s *Store) GetWorker(id string) (*domain.Worker, error) {
	row := s.db.QueryRow(
		`SELECT id, name, role, persona, COALESCE(session_id,''), COALESCE(node_id,''), COALESCE(channels,'[]'), triggers, tool_scope, COALESCE(scope,'{}'), review_mode, status, COALESCE(webhook_secret,''), COALESCE(channel_config,'{}'), created_at, updated_at
		 FROM workers WHERE id = ?`, id)
	return scanWorker(row)
}

// FindWorkerByRole finds the first worker with the given role.
func (s *Store) FindWorkerByRole(role string) (*domain.Worker, error) {
	row := s.db.QueryRow(
		`SELECT id, name, role, persona, COALESCE(session_id,''), COALESCE(node_id,''), COALESCE(channels,'[]'), triggers, tool_scope, COALESCE(scope,'{}'), review_mode, status, COALESCE(webhook_secret,''), COALESCE(channel_config,'{}'), created_at, updated_at
		 FROM workers WHERE role = ? LIMIT 1`, role)
	return scanWorker(row)
}

// ListWorkers returns all workers ordered by most recently updated.
func (s *Store) ListWorkers() ([]domain.Worker, error) {
	rows, err := s.db.Query(
		`SELECT id, name, role, persona, COALESCE(session_id,''), COALESCE(node_id,''), COALESCE(channels,'[]'), triggers, tool_scope, COALESCE(scope,'{}'), review_mode, status, COALESCE(webhook_secret,''), COALESCE(channel_config,'{}'), created_at, updated_at
		 FROM workers ORDER BY updated_at DESC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var workers []domain.Worker
	for rows.Next() {
		w, err := scanWorkerRows(rows)
		if err != nil {
			return nil, err
		}
		workers = append(workers, *w)
	}
	return workers, rows.Err()
}

// UpdateWorkerStatus updates the status field of a worker.
func (s *Store) UpdateWorkerStatus(id, status string) error {
	_, err := s.db.Exec(`UPDATE workers SET status = ?, updated_at = datetime('now') WHERE id = ?`, status, id)
	return err
}

// UpdateWorkerSessionID sets the session ID for a worker.
func (s *Store) UpdateWorkerSessionID(id, sessionID string) error {
	_, err := s.db.Exec(`UPDATE workers SET session_id = NULLIF(?, ''), updated_at = datetime('now') WHERE id = ?`, sessionID, id)
	return err
}

// ClearWorkerWebhookSecret empties a worker's webhook_secret column once the
// Hub keeps the secret in the credential store. It leaves updated_at alone.
func (s *Store) ClearWorkerWebhookSecret(id string) error {
	if _, err := s.db.Exec(`UPDATE workers SET webhook_secret = '' WHERE id = ?`, id); err != nil {
		return fmt.Errorf("clearing webhook secret of worker %s: %w", id, err)
	}
	return nil
}

// UpdateWorker updates the mutable fields of a worker.
func (s *Store) UpdateWorker(w *domain.Worker) error {
	_, err := s.db.Exec(`UPDATE workers SET
		name = ?, role = ?, persona = ?, node_id = ?, channels = ?, triggers = ?,
		tool_scope = ?, scope = ?, review_mode = ?, channel_config = ?, updated_at = datetime('now')
		WHERE id = ?`,
		w.Name, w.Role, w.Persona, w.NodeID, w.Channels, w.Triggers,
		w.ToolScope, w.Scope, w.ReviewMode, w.ChannelConfig, w.ID)
	return err
}

// DeleteWorker removes a worker and its activity by ID.
func (s *Store) DeleteWorker(id string) error {
	_, err := s.db.Exec(`DELETE FROM workers WHERE id = ?`, id)
	return err
}

func scanWorker(row *sql.Row) (*domain.Worker, error) {
	var w domain.Worker
	var createdStr, updatedStr string
	err := row.Scan(&w.ID, &w.Name, &w.Role, &w.Persona, &w.SessionID, &w.NodeID,
		&w.Channels, &w.Triggers, &w.ToolScope, &w.Scope, &w.ReviewMode, &w.Status, &w.WebhookSecret, &w.ChannelConfig,
		&createdStr, &updatedStr)
	if err != nil {
		return nil, err
	}
	if t, err := time.Parse("2006-01-02 15:04:05", createdStr); err == nil {
		w.CreatedAt = t
	}
	if t, err := time.Parse("2006-01-02 15:04:05", updatedStr); err == nil {
		w.UpdatedAt = t
	}
	return &w, nil
}

func scanWorkerRows(rows *sql.Rows) (*domain.Worker, error) {
	var w domain.Worker
	var createdStr, updatedStr string
	err := rows.Scan(&w.ID, &w.Name, &w.Role, &w.Persona, &w.SessionID, &w.NodeID,
		&w.Channels, &w.Triggers, &w.ToolScope, &w.Scope, &w.ReviewMode, &w.Status, &w.WebhookSecret, &w.ChannelConfig,
		&createdStr, &updatedStr)
	if err != nil {
		return nil, err
	}
	if t, err := time.Parse("2006-01-02 15:04:05", createdStr); err == nil {
		w.CreatedAt = t
	}
	if t, err := time.Parse("2006-01-02 15:04:05", updatedStr); err == nil {
		w.UpdatedAt = t
	}
	return &w, nil
}

// CreateWorkerActivity inserts a new worker activity record.
func (s *Store) CreateWorkerActivity(a *domain.WorkerActivity) error {
	_, err := s.db.Exec(`INSERT INTO worker_activity (id, worker_id, kind, content, status, metadata)
		VALUES (?, ?, ?, ?, ?, ?)`,
		a.ID, a.WorkerID, a.Kind, a.Content, a.Status, a.Metadata)
	return err
}

// GetWorkerActivity retrieves a single activity by ID.
func (s *Store) GetWorkerActivity(id string) (*domain.WorkerActivity, error) {
	row := s.db.QueryRow(
		`SELECT id, worker_id, kind, content, status, metadata, created_at, updated_at
		 FROM worker_activity WHERE id = ?`, id)
	var a domain.WorkerActivity
	var createdStr, updatedStr string
	err := row.Scan(&a.ID, &a.WorkerID, &a.Kind, &a.Content, &a.Status, &a.Metadata, &createdStr, &updatedStr)
	if err != nil {
		return nil, err
	}
	if t, err := time.Parse("2006-01-02 15:04:05", createdStr); err == nil {
		a.CreatedAt = t
	}
	if t, err := time.Parse("2006-01-02 15:04:05", updatedStr); err == nil {
		a.UpdatedAt = t
	}
	return &a, nil
}

// ListWorkerActivity returns recent activity for a worker, newest first.
func (s *Store) ListWorkerActivity(workerID string, limit int) ([]domain.WorkerActivity, error) {
	if limit <= 0 {
		limit = 50
	}
	rows, err := s.db.Query(
		`SELECT id, worker_id, kind, content, status, metadata, created_at, updated_at
		 FROM worker_activity WHERE worker_id = ? ORDER BY created_at DESC LIMIT ?`, workerID, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var activities []domain.WorkerActivity
	for rows.Next() {
		var a domain.WorkerActivity
		var createdStr, updatedStr string
		if err := rows.Scan(&a.ID, &a.WorkerID, &a.Kind, &a.Content, &a.Status, &a.Metadata, &createdStr, &updatedStr); err != nil {
			return nil, err
		}
		if t, err := time.Parse("2006-01-02 15:04:05", createdStr); err == nil {
			a.CreatedAt = t
		}
		if t, err := time.Parse("2006-01-02 15:04:05", updatedStr); err == nil {
			a.UpdatedAt = t
		}
		activities = append(activities, a)
	}
	return activities, rows.Err()
}

// UpdateWorkerActivityStatus updates the status of an activity record.
func (s *Store) UpdateWorkerActivityStatus(id, status string) error {
	_, err := s.db.Exec(`UPDATE worker_activity SET status = ?, updated_at = datetime('now') WHERE id = ?`, status, id)
	return err
}
