// Copyright (c) 2026 muxd.sh by Bata Labs
// SPDX-License-Identifier: MIT

package hub

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"net"
	"net/http"
	"strconv"
	"time"

	"github.com/batalabs/muxd/internal/domain"
)

// LocalWorker is the enrollment of the worker the shared Hub runs in its own
// process. URL is the Hub's loopback-only worker listener.
type LocalWorker struct {
	ID         string
	Credential string
	URL        string
}

type localListenerKey struct{}

// fromLocalWorkerListener reports whether r arrived on the Hub's loopback
// worker listener, which only processes on this computer can reach.
func fromLocalWorkerListener(r *http.Request) bool {
	marked, _ := r.Context().Value(localListenerKey{}).(bool)
	return marked
}

// EnableLocalWorker enrolls the worker that runs inside this Hub process and
// starts a loopback listener for it. The worker is a normal enrolled worker
// with its own credential: it shows in Worker access and the owner grants it
// to members. Each Hub start keeps its ID and grants and issues a fresh
// credential, revoking the previous one. Call it after the Hub is ready.
func (h *Hub) EnableLocalWorker(ctx context.Context, name string) (LocalWorker, error) {
	if h.accounts == nil {
		return LocalWorker{}, errors.New("a same-machine worker needs a shared Hub")
	}
	h.workerOpsMu.Lock()
	defer h.workerOpsMu.Unlock()
	id, secret, err := h.enrollLocalWorker(ctx, name, time.Now())
	if err != nil {
		return LocalWorker{}, fmt.Errorf("enrolling the worker on this machine: %w", err)
	}
	if h.localServer == nil {
		if err := h.startLocalWorkerListener(); err != nil {
			return LocalWorker{}, err
		}
	}
	h.mu.Lock()
	h.localWorkerID = id
	h.mu.Unlock()
	return LocalWorker{ID: id, Credential: secret, URL: "http://" + h.localServer.addr}, nil
}

func (h *Hub) enrollLocalWorker(ctx context.Context, name string, now time.Time) (string, string, error) {
	secret, digest, err := newHubCredential()
	if err != nil {
		return "", "", err
	}
	tx, err := h.db.BeginTx(ctx, nil)
	if err != nil {
		return "", "", err
	}
	defer tx.Rollback()
	var id string
	err = tx.QueryRowContext(ctx, "SELECT id FROM hub_auth_workers WHERE local = 1 ORDER BY enrolled_at LIMIT 1").Scan(&id)
	switch {
	case errors.Is(err, sql.ErrNoRows):
		id = domain.NewUUID()
		_, err = tx.ExecContext(ctx, "INSERT INTO hub_auth_workers (id, name, enrolled_at, endpoint, local) VALUES (?, ?, ?, ?, 1)",
			id, name, now.UnixMilli(), localWorkerPlaceholder)
	case err == nil:
		_, err = tx.ExecContext(ctx, "UPDATE hub_auth_devices SET revoked_at = ? WHERE worker_id = ? AND revoked_at IS NULL", now.UnixMilli(), id)
	}
	if err != nil {
		return "", "", err
	}
	if _, err := tx.ExecContext(ctx, `
 INSERT INTO hub_auth_devices (id, kind, label, worker_id, digest, created_at, expires_at)
 VALUES (?, 'worker', ?, ?, ?, ?, ?)`, domain.NewUUID(), name, id, digest[:], now.UnixMilli(), now.Add(deviceLifetime).UnixMilli()); err != nil {
		return "", "", err
	}
	return id, secret, tx.Commit()
}

// localWorkerPlaceholder is the same-machine worker's endpoint until it
// registers and reports its loopback port.
const localWorkerPlaceholder = "http://127.0.0.1"

type localWorkerServer struct {
	server *http.Server
	addr   string
}

func (h *Hub) startLocalWorkerListener() error {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return fmt.Errorf("listening for the worker on this machine: %w", err)
	}
	mux := http.NewServeMux()
	h.registerWorkerRoutes(mux)
	server := newHubServer(mux)
	server.ConnContext = func(ctx context.Context, _ net.Conn) context.Context {
		return context.WithValue(ctx, localListenerKey{}, true)
	}
	h.localServer = &localWorkerServer{server: server, addr: ln.Addr().String()}
	go func() {
		if err := server.Serve(ln); err != nil && !errors.Is(err, http.ErrServerClosed) {
			h.logf("worker listener on this machine: %v", err)
		}
	}()
	return nil
}

// localEndpoint is where the Hub reaches the same-machine worker: loopback,
// on the port the worker reported.
func localEndpoint(port int) (string, error) {
	if port < 1 || port > 65535 {
		return "", errors.New("invalid worker port")
	}
	return "http://" + net.JoinHostPort("127.0.0.1", strconv.Itoa(port)), nil
}
