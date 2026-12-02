// Copyright (c) 2026 muxd.sh by Bata Labs
// SPDX-License-Identifier: MIT

package store

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"os"
	"strings"
	"time"

	"github.com/batalabs/muxd/internal/domain"
)

// ScheduledToolJob is a queued tool call for deferred execution.
type ScheduledToolJob struct {
	ID            string
	ToolName      string
	ToolInput     map[string]any
	ScheduledFor  time.Time
	Recurrence    string
	Status        string
	AttemptCount  int
	LastError     string
	LastResult    string
	LastAttemptAt *time.Time
	CompletedAt   *time.Time
	CreatedAt     time.Time
}

// CreateScheduledToolJob enqueues a generic tool call for future execution.
func (s *Store) CreateScheduledToolJob(toolName string, toolInput map[string]any, scheduledFor time.Time, recurrence string) (string, error) {
	if recurrence == "" {
		recurrence = "once"
	}
	payload, err := json.Marshal(toolInput)
	if err != nil {
		return "", fmt.Errorf("marshal tool input: %w", err)
	}
	id := domain.NewUUID()
	_, err = s.db.Exec(
		`INSERT INTO scheduled_tool_jobs (id, tool_name, tool_input_json, scheduled_for, recurrence, status)
		 VALUES (?, ?, ?, ?, ?, 'pending')`,
		id, strings.ToLower(strings.TrimSpace(toolName)), string(payload), scheduledFor.UTC().Format(time.RFC3339), recurrence,
	)
	if err != nil {
		return "", err
	}
	return id, nil
}

// ListScheduledToolJobs returns queued jobs ordered by schedule time.
func (s *Store) ListScheduledToolJobs(limit int) ([]ScheduledToolJob, error) {
	if limit <= 0 {
		limit = 50
	}
	rows, err := s.db.Query(
		`SELECT id, tool_name, tool_input_json, scheduled_for, recurrence, status, attempt_count, last_error, last_result,
		        COALESCE(last_attempt_at,''), COALESCE(completed_at,''), created_at
		   FROM scheduled_tool_jobs
		  ORDER BY scheduled_for ASC
		  LIMIT ?`, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	return scanScheduledToolJobs(rows)
}

// DueScheduledToolJobs returns pending jobs due for execution.
func (s *Store) DueScheduledToolJobs(now time.Time, limit int) ([]ScheduledToolJob, error) {
	if limit <= 0 {
		limit = 20
	}
	rows, err := s.db.Query(
		`SELECT id, tool_name, tool_input_json, scheduled_for, recurrence, status, attempt_count, last_error, last_result,
		        COALESCE(last_attempt_at,''), COALESCE(completed_at,''), created_at
		   FROM scheduled_tool_jobs
		  WHERE status = 'pending' AND scheduled_for <= ?
		  ORDER BY scheduled_for ASC
		  LIMIT ?`,
		now.UTC().Format(time.RFC3339), limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	return scanScheduledToolJobs(rows)
}

// ClaimScheduledToolJob atomically claims one pending occurrence.
func (s *Store) ClaimScheduledToolJob(id string, scheduledFor, attempted time.Time, epoch string) (ScheduledToolJob, bool, error) {
	rows, err := s.db.Query(
		"UPDATE scheduled_tool_jobs SET status = 'running', last_attempt_at = ?, epoch = ? "+
			"WHERE id = ? AND scheduled_for = ? AND status = 'pending' "+
			"RETURNING id, tool_name, tool_input_json, scheduled_for, recurrence, status, attempt_count, last_error, last_result, "+
			"COALESCE(last_attempt_at,''), COALESCE(completed_at,''), created_at",
		attempted.UTC().Format(time.RFC3339), epoch, id, scheduledFor.UTC().Format(time.RFC3339),
	)
	if err != nil {
		return ScheduledToolJob{}, false, err
	}
	defer rows.Close()
	jobs, err := scanScheduledToolJobs(rows)
	if err != nil || len(jobs) == 0 {
		return ScheduledToolJob{}, false, err
	}
	return jobs[0], true, nil
}

// ReconcileScheduledToolJobs records any prior daemon's incomplete claims.
func (s *Store) ReconcileScheduledToolJobs(epoch string) error {
	_, err := s.db.Exec("UPDATE scheduled_tool_jobs SET status = 'uncertain', last_error = ? WHERE status = 'running' AND epoch <> ?",
		"daemon exited before reporting the scheduled outcome", epoch)
	return err
}

// CancelScheduledToolJob marks a job as canceled.
func (s *Store) CancelScheduledToolJob(id string) error {
	_, err := s.db.Exec(
		`UPDATE scheduled_tool_jobs
		    SET status = 'cancelled'
		  WHERE id = ? AND status IN ('pending', 'failed', 'uncertain')`,
		id,
	)
	return err
}

// MarkScheduledToolJobSucceeded records a successful execution.
func (s *Store) MarkScheduledToolJobSucceeded(id, result string, completedAt time.Time) error {
	result = truncateStoreText(result, 4000)
	_, err := s.db.Exec(
		`UPDATE scheduled_tool_jobs
		    SET status = 'completed',
		        last_result = ?,
		        last_error = '',
		        attempt_count = attempt_count + 1,
		        last_attempt_at = ?,
		        completed_at = ?
		  WHERE id = ?`,
		result, completedAt.UTC().Format(time.RFC3339), completedAt.UTC().Format(time.RFC3339), id,
	)
	return err
}

// MarkScheduledToolJobFailed records a failed execution.
func (s *Store) MarkScheduledToolJobFailed(id, lastErr, result string, attemptedAt time.Time) error {
	lastErr = truncateStoreText(lastErr, 2000)
	result = truncateStoreText(result, 4000)
	_, err := s.db.Exec(
		`UPDATE scheduled_tool_jobs
		    SET status = 'failed',
		        last_error = ?,
		        last_result = ?,
		        attempt_count = attempt_count + 1,
		        last_attempt_at = ?,
		        completed_at = NULL
		  WHERE id = ?`,
		lastErr, result, attemptedAt.UTC().Format(time.RFC3339), id,
	)
	return err
}

// UpdateScheduledToolJob updates a pending job's tool input, scheduled time, and/or recurrence.
// Only fields with non-nil/non-empty values are updated. Only modifies jobs with status = 'pending'.
func (s *Store) UpdateScheduledToolJob(id string, toolInput map[string]any, scheduledFor *time.Time, recurrence *string) error {
	var setClauses []string
	var args []any

	if toolInput != nil {
		payload, err := json.Marshal(toolInput)
		if err != nil {
			return fmt.Errorf("marshal tool input: %w", err)
		}
		setClauses = append(setClauses, "tool_input_json = ?")
		args = append(args, string(payload))
	}
	if scheduledFor != nil {
		setClauses = append(setClauses, "scheduled_for = ?")
		args = append(args, scheduledFor.UTC().Format(time.RFC3339))
	}
	if recurrence != nil {
		setClauses = append(setClauses, "recurrence = ?")
		args = append(args, *recurrence)
	}

	if len(setClauses) == 0 {
		return fmt.Errorf("no fields to update")
	}

	args = append(args, id)
	query := fmt.Sprintf(
		"UPDATE scheduled_tool_jobs SET %s WHERE id = ? AND status = 'pending'",
		strings.Join(setClauses, ", "),
	)
	_, err := s.db.Exec(query, args...)
	return err
}

// RescheduleScheduledToolJob sets next execution time for recurring jobs.
// It keeps last_error, so a failed run stays visible until a run succeeds.
func (s *Store) RescheduleScheduledToolJob(id string, next time.Time) error {
	_, err := s.db.Exec(
		`UPDATE scheduled_tool_jobs
		    SET status = 'pending',
		        scheduled_for = ?,
		        completed_at = NULL
		  WHERE id = ?`,
		next.UTC().Format(time.RFC3339), id,
	)
	return err
}

func scanScheduledToolJobs(rows *sql.Rows) ([]ScheduledToolJob, error) {
	var out []ScheduledToolJob
	for rows.Next() {
		var item ScheduledToolJob
		var inputJSON, scheduledForStr, lastAttemptStr, completedAtStr, createdAtStr string
		if err := rows.Scan(
			&item.ID,
			&item.ToolName,
			&inputJSON,
			&scheduledForStr,
			&item.Recurrence,
			&item.Status,
			&item.AttemptCount,
			&item.LastError,
			&item.LastResult,
			&lastAttemptStr,
			&completedAtStr,
			&createdAtStr,
		); err != nil {
			return nil, err
		}
		if t, err := parseAnyTime(scheduledForStr); err == nil {
			item.ScheduledFor = t
		}
		if t, err := parseAnyTime(createdAtStr); err == nil {
			item.CreatedAt = t
		}
		if strings.TrimSpace(inputJSON) != "" {
			if err := json.Unmarshal([]byte(inputJSON), &item.ToolInput); err != nil {
				fmt.Fprintf(os.Stderr, "store: unmarshal tool input: %v\n", err)
			}
		}
		if item.ToolInput == nil {
			item.ToolInput = map[string]any{}
		}
		if t, ok := parseOptionalTime(lastAttemptStr); ok {
			item.LastAttemptAt = &t
		}
		if t, ok := parseOptionalTime(completedAtStr); ok {
			item.CompletedAt = &t
		}
		out = append(out, item)
	}
	return out, rows.Err()
}

func truncateStoreText(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[:n] + "..."
}

func parseOptionalTime(s string) (time.Time, bool) {
	s = strings.TrimSpace(s)
	if s == "" {
		return time.Time{}, false
	}
	t, err := parseAnyTime(s)
	if err != nil {
		return time.Time{}, false
	}
	return t, true
}

func parseAnyTime(s string) (time.Time, error) {
	if t, err := time.Parse(time.RFC3339, s); err == nil {
		return t, nil
	}
	return time.Parse("2006-01-02 15:04:05", s)
}
