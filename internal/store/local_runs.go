// Copyright (c) 2026 muxd.sh by Bata Labs
// SPDX-License-Identifier: MIT

package store

import (
	"time"

	"github.com/batalabs/muxd/internal/domain"
)

type LocalRun struct {
	ID         string
	Engine     string
	Workspace  string
	OwnerPID   int
	Epoch      string `json:"-"`
	Status     string
	Output     string
	Error      string
	StartedAt  string
	FinishedAt string
}

func (s *Store) migrateLocalRuns() error {
	_, err := s.db.Exec(
		"CREATE TABLE IF NOT EXISTS local_runs (" +
			"id TEXT PRIMARY KEY, engine TEXT NOT NULL, workspace TEXT NOT NULL, owner_pid INTEGER NOT NULL," +
			"status TEXT NOT NULL, output TEXT NOT NULL DEFAULT '', error TEXT NOT NULL DEFAULT ''," +
			"started_at TEXT NOT NULL, finished_at TEXT NOT NULL DEFAULT '', epoch TEXT NOT NULL DEFAULT '')",
	)
	if err != nil {
		return err
	}
	return s.ensureExecutionEpoch("local_runs")
}

func (s *Store) StartLocalRun(engine, workspace string, pid int, epoch string) (LocalRun, error) {
	run := LocalRun{
		ID: domain.NewUUID(), Engine: engine, Workspace: workspace, OwnerPID: pid, Epoch: epoch,
		Status: "running", StartedAt: time.Now().UTC().Format(time.RFC3339Nano),
	}
	_, err := s.db.Exec(
		"INSERT INTO local_runs (id, engine, workspace, owner_pid, status, started_at, epoch) VALUES (?, ?, ?, ?, ?, ?, ?)",
		run.ID, run.Engine, run.Workspace, run.OwnerPID, run.Status, run.StartedAt, run.Epoch,
	)
	return run, err
}

func (s *Store) GetLocalRun(id string) (LocalRun, error) {
	var run LocalRun
	err := s.db.QueryRow(
		"SELECT id, engine, workspace, owner_pid, status, output, error, started_at, finished_at, epoch FROM local_runs WHERE id = ?", id,
	).Scan(&run.ID, &run.Engine, &run.Workspace, &run.OwnerPID, &run.Status, &run.Output, &run.Error, &run.StartedAt, &run.FinishedAt, &run.Epoch)
	return run, err
}

func (s *Store) AppendLocalRunOutput(id, output string) error {
	_, err := s.db.Exec("UPDATE local_runs SET output = output || ? WHERE id = ? AND status = 'running'", output, id)
	return err
}

func (s *Store) FinishLocalRun(id, status, message string) error {
	_, err := s.db.Exec(
		"UPDATE local_runs SET status = ?, error = ?, finished_at = ? WHERE id = ? AND status = 'running'",
		status, message, time.Now().UTC().Format(time.RFC3339Nano), id,
	)
	return err
}

func (s *Store) ensureExecutionEpoch(table string) error {
	var count int
	if err := s.db.QueryRow("SELECT COUNT(*) FROM pragma_table_info(?) WHERE name = 'epoch'", table).Scan(&count); err != nil {
		return err
	}
	if count != 0 {
		return nil
	}
	_, err := s.db.Exec("ALTER TABLE " + table + " ADD COLUMN epoch TEXT NOT NULL DEFAULT ''")
	return err
}
