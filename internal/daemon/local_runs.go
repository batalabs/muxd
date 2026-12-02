// Copyright (c) 2026 muxd.sh by Bata Labs
// SPDX-License-Identifier: MIT

package daemon

import (
	"context"
	"crypto/subtle"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/batalabs/muxd/internal/codex"
	"github.com/batalabs/muxd/internal/store"
)

const maxRunOutput = 256 << 10

type localRunRequest struct {
	Engine        string
	Workspace     string
	Prompt        string
	TimeoutMillis int64
}

type localRunManager struct {
	mu       sync.Mutex
	wg       sync.WaitGroup
	cancel   map[string]context.CancelFunc
	closed   bool
	runCodex func(context.Context, string, string, io.Writer) error
}

func (m *localRunManager) stop(ctx context.Context) {
	m.mu.Lock()
	m.closed = true
	for _, cancel := range m.cancel {
		cancel()
	}
	m.mu.Unlock()

	done := make(chan struct{})
	go func() {
		m.wg.Wait()
		close(done)
	}()
	select {
	case <-done:
	case <-ctx.Done():
	}
}

func (s *Server) registerLocalRunRoutes(mux *http.ServeMux) {
	mux.HandleFunc("POST /api/local/runs", s.requireLocalRunAuth(s.startLocalRun))
	mux.HandleFunc("GET /api/local/runs/{id}", s.requireLocalRunAuth(s.getLocalRun))
	mux.HandleFunc("DELETE /api/local/runs/{id}", s.requireLocalRunAuth(s.cancelLocalRun))
}

func (s *Server) requireLocalRunAuth(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		peer, _, err := net.SplitHostPort(r.RemoteAddr)
		if err != nil || !net.ParseIP(peer).IsLoopback() ||
			s.localRunToken == "" || subtle.ConstantTimeCompare([]byte(authorizationToken(r)), []byte(s.localRunToken)) != 1 {
			writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "local execution authorization required"})
			return
		}
		w.Header().Set("Cache-Control", "no-store")
		next(w, r)
	}
}

func (s *Server) startLocalRun(w http.ResponseWriter, r *http.Request) {
	var req localRunRequest
	decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, 448<<10))
	err := decoder.Decode(&req)
	if err != nil || req.Engine != "codex" || !filepath.IsAbs(req.Workspace) || len(req.Prompt) > 64<<10 ||
		strings.TrimSpace(req.Prompt) == "" || req.TimeoutMillis < 1 || req.TimeoutMillis > time.Hour.Milliseconds() {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid local Codex request"})
		return
	}
	if dir, err := os.Stat(req.Workspace); err != nil || !dir.IsDir() {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "workspace must be an existing directory"})
		return
	}

	m := &s.localRuns
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.closed || len(m.cancel) != 0 {
		writeJSON(w, http.StatusConflict, map[string]string{"error": "a local run is active or the worker is stopping"})
		return
	}
	run, err := s.store.StartLocalRun(req.Engine, req.Workspace, os.Getpid(), s.executionEpoch)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "could not record local run"})
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Duration(req.TimeoutMillis)*time.Millisecond)
	if m.cancel == nil {
		m.cancel = make(map[string]context.CancelFunc)
	}
	m.cancel[run.ID] = cancel
	m.wg.Add(1)
	go s.executeLocalRun(ctx, cancel, run, req.Prompt)
	writeJSON(w, http.StatusCreated, run)
}

func (s *Server) executeLocalRun(ctx context.Context, cancel context.CancelFunc, run store.LocalRun, prompt string) {
	m := &s.localRuns
	defer m.wg.Done()
	defer cancel()
	defer func() {
		m.mu.Lock()
		delete(m.cancel, run.ID)
		m.mu.Unlock()
	}()

	output := &localRunWriter{store: s.store, id: run.ID}
	runner := m.runCodex
	if runner == nil {
		runner = codex.Run
	}
	err := runner(ctx, run.Workspace, prompt, output)
	status, message := "completed", ""
	if err != nil {
		status, message = "failed", err.Error()
		if errors.Is(err, context.Canceled) {
			status = "cancelled"
		}
	}
	if err := s.store.FinishLocalRun(run.ID, status, message); err != nil {
		s.errorf("local run %s finish: %v", run.ID, err)
	}
}

type localRunWriter struct {
	store *store.Store
	id    string
	size  int
}

func (w *localRunWriter) Write(data []byte) (int, error) {
	if len(data) > maxRunOutput-w.size {
		return 0, fmt.Errorf("local run output exceeded 256 KiB")
	}
	if err := w.store.AppendLocalRunOutput(w.id, string(data)); err != nil {
		return 0, err
	}
	w.size += len(data)
	return len(data), nil
}

func (s *Server) getLocalRun(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	run, err := s.store.GetLocalRun(id)
	switch {
	case errors.Is(err, sql.ErrNoRows):
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "local run not found"})
		return
	case err != nil:
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "could not load local run"})
		return
	}
	if run.Status == "running" && run.Epoch != s.executionEpoch {
		const message = "worker exited before recording the run outcome"
		if err := s.store.FinishLocalRun(id, "interrupted", message); err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "could not reconcile local run"})
			return
		}
		run, err = s.store.GetLocalRun(id)
		if err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "could not reload local run"})
			return
		}
	}
	writeJSON(w, http.StatusOK, run)
}

func (s *Server) cancelLocalRun(w http.ResponseWriter, r *http.Request) {
	m := &s.localRuns
	m.mu.Lock()
	cancel, ok := m.cancel[r.PathValue("id")]
	m.mu.Unlock()
	if !ok {
		writeJSON(w, http.StatusConflict, map[string]string{"error": "local run is not active on this worker"})
		return
	}
	cancel()
	w.WriteHeader(http.StatusAccepted)
}

// RunLocalCodex starts a durable run and writes any new output as it arrives.
func (c *DaemonClient) RunLocalCodex(ctx context.Context, workspace, prompt string, timeout time.Duration, out io.Writer, onStart func(string)) error {
	absWorkspace, err := filepath.Abs(workspace)
	if err != nil {
		return err
	}
	body, err := json.Marshal(localRunRequest{
		Engine: "codex", Workspace: absWorkspace, Prompt: prompt, TimeoutMillis: timeout.Milliseconds(),
	})
	if err != nil {
		return err
	}
	created, err := c.localRunRequest(ctx, http.MethodPost, "/api/local/runs", strings.NewReader(string(body)), http.StatusCreated)
	if err != nil {
		return fmt.Errorf("start local run: %w", err)
	}
	if onStart != nil {
		onStart(created.ID)
	}
	path := "/api/local/runs/" + created.ID
	ticker := time.NewTicker(200 * time.Millisecond)
	defer ticker.Stop()
	size := 0
	for {
		run, err := c.localRunRequest(ctx, http.MethodGet, path, nil, http.StatusOK)
		if err != nil {
			if ctx.Err() != nil {
				// Cancellation must use a separate context from the interrupted wait.
				cancelCtx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
				defer cancel()
				_, cancelErr := c.localRunRequest(cancelCtx, http.MethodDelete, path, nil, http.StatusAccepted)
				return errors.Join(ctx.Err(), cancelErr)
			}
			return fmt.Errorf("read local run %s: %w", created.ID, err)
		}
		if len(run.Output) < size {
			return fmt.Errorf("local run %s returned truncated output", created.ID)
		}
		if _, err := io.WriteString(out, run.Output[size:]); err != nil {
			return err
		}
		size = len(run.Output)
		if run.Status == "completed" {
			return nil
		}
		if run.Status != "running" {
			return fmt.Errorf("local run %s %s: %s", run.ID, run.Status, run.Error)
		}
		select {
		case <-ctx.Done():
		case <-ticker.C:
		}
	}
}

// LocalRunStatus retrieves the persisted execution result.
func (c *DaemonClient) LocalRunStatus(ctx context.Context, id string) (store.LocalRun, error) {
	if id == "" || strings.ContainsAny(id, "/?#") {
		return store.LocalRun{}, errors.New("invalid local run ID")
	}
	return c.localRunRequest(ctx, http.MethodGet, "/api/local/runs/"+id, nil, http.StatusOK)
}

// CancelLocalRun asks the owning daemon to stop an active run.
func (c *DaemonClient) CancelLocalRun(ctx context.Context, id string) error {
	if id == "" || strings.ContainsAny(id, "/?#") {
		return errors.New("invalid local run ID")
	}
	_, err := c.localRunRequest(ctx, http.MethodDelete, "/api/local/runs/"+id, nil, http.StatusAccepted)
	return err
}

func (c *DaemonClient) localRunRequest(ctx context.Context, method, path string, body io.Reader, status int) (store.LocalRun, error) {
	var run store.LocalRun
	req, err := http.NewRequestWithContext(ctx, method, c.BaseURL()+path, body)
	if err != nil {
		return run, err
	}
	req.Header.Set("Content-Type", "application/json")
	res, err := c.do(req)
	if err != nil {
		return run, err
	}
	defer res.Body.Close()
	if res.StatusCode != status {
		var message struct{ Error string }
		_ = json.NewDecoder(io.LimitReader(res.Body, 4096)).Decode(&message)
		return run, fmt.Errorf("HTTP %d: %s", res.StatusCode, message.Error)
	}
	if method == http.MethodDelete {
		return run, nil
	}
	err = json.NewDecoder(io.LimitReader(res.Body, 6*maxRunOutput+65536)).Decode(&run)
	return run, err
}
