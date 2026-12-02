// Copyright (c) 2026 muxd.sh by Bata Labs
// SPDX-License-Identifier: MIT

package hub

import (
	"bytes"
	"crypto/x509"
	"database/sql"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/batalabs/muxd/internal/domain"
)

func (h *Hub) storeMemberWorkerGrant(r *http.Request, subject string) error {
	ctx := r.Context()
	workerID := r.PathValue("id")
	tx, err := h.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var activeWorker string
	err = tx.QueryRowContext(ctx, `SELECT worker_id FROM hub_auth_devices
 WHERE worker_id=? AND kind='worker' AND revoked_at IS NULL AND expires_at > ? LIMIT 1`, workerID, time.Now().UnixMilli()).Scan(&activeWorker)
	if err != nil {
		return err
	}
	// OIDC pre-admits a subject on first grant. Password accounts exist only
	// through an invite, so a grant never creates one.
	if h.accounts.password == nil {
		_, err = tx.ExecContext(ctx, `INSERT INTO hub_auth_members(id,issuer,subject,role) VALUES (?,?,?,'member')
 ON CONFLICT(issuer,subject) DO NOTHING`, domain.NewUUID(), h.accounts.issuer, subject)
		if err != nil {
			return err
		}
	}
	var memberID, role string
	err = tx.QueryRowContext(ctx, `SELECT id, role FROM hub_auth_members WHERE issuer=? AND subject=?
 AND revoked_at IS NULL`, h.accounts.issuer, subject).Scan(&memberID, &role)
	if errors.Is(err, sql.ErrNoRows) {
		return errHubCredential
	}
	if err != nil {
		return err
	}
	if canAdminister(role) {
		return errAdministratorGrant
	}
	_, err = tx.ExecContext(ctx, `INSERT INTO hub_auth_worker_grants(member_id,worker_id) VALUES (?,?)
 ON CONFLICT(member_id,worker_id) DO NOTHING`, memberID, activeWorker)
	if err != nil {
		return err
	}
	return tx.Commit()
}

func (h *Hub) redeemWorkerInvitation(w http.ResponseWriter, r *http.Request) {
	if !h.accountRoute(w, r) {
		return
	}
	var input struct{ Code, Name, CSR string }
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 2048+2*maxWorkerCSR)).Decode(&input); err != nil {
		http.Error(w, "Invalid worker enrollment", http.StatusBadRequest)
		return
	}
	name := strings.TrimSpace(input.Name)
	if name == "" || len(name) > 120 {
		http.Error(w, "Invalid worker name", http.StatusBadRequest)
		return
	}
	// A worker may ask for a certificate from the built-in CA. A bad request
	// is refused before the pairing code is spent.
	var csr *x509.CertificateRequest
	if input.CSR != "" {
		var err error
		if csr, err = parseWorkerCSR(input.CSR); err != nil {
			http.Error(w, "Invalid certificate request", http.StatusBadRequest)
			return
		}
	}
	device, secret, err := enrollWorker(r.Context(), h.db, input.Code, name, time.Now())
	if errors.Is(err, errHubCredential) {
		http.Error(w, "Worker code expired or already used", http.StatusUnauthorized)
		return
	}
	if err != nil {
		http.Error(w, "Could not enroll worker", http.StatusServiceUnavailable)
		return
	}
	result := map[string]string{"id": device.workerID, "credential": secret}
	if csr != nil {
		var endpoint string
		err := h.db.QueryRowContext(r.Context(), "SELECT endpoint FROM hub_auth_workers WHERE id = ?", device.workerID).Scan(&endpoint)
		var cert []byte
		if err == nil {
			cert, err = h.workerCertificate(csr, endpoint)
		}
		if err != nil {
			h.logf("issuing a worker certificate: %v", err)
		}
		if cert != nil {
			result["certificate"], result["endpoint"] = string(cert), endpoint
		}
	}
	writeHubJSON(w, http.StatusCreated, result)
}

// scopedWorkerOperation leaves each worker's authority at its own ID. It runs
// after request decoding so slow bodies do not hold the worker mutation lock.
func (h *Hub) scopedWorkerOperation(w http.ResponseWriter, r *http.Request, run func(hubDevice)) {
	h.workerOpsMu.Lock()
	defer h.workerOpsMu.Unlock()
	worker, err := authenticateHubDevice(r.Context(), h.db, accountBearer(r), workerDevice, time.Now())
	if errors.Is(err, errHubCredential) {
		http.Error(w, "Worker sign-in required", http.StatusUnauthorized)
		return
	}
	if err != nil {
		http.Error(w, "Worker access unavailable", http.StatusServiceUnavailable)
		return
	}
	if id := r.PathValue("id"); id != "" && id != worker.workerID {
		http.Error(w, "Worker access denied", http.StatusForbidden)
		return
	}
	if err := renewHubDevice(r.Context(), h.db, worker, time.Now()); err != nil {
		http.Error(w, "Worker access unavailable", http.StatusServiceUnavailable)
		return
	}
	run(worker)
}

func (h *Hub) enrolledWorkerHeartbeat(w http.ResponseWriter, r *http.Request) {
	if !h.accountRoute(w, r) {
		return
	}
	var req heartbeatRequest
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 64<<10)).Decode(&req); err != nil && !errors.Is(err, io.EOF) {
		http.Error(w, "Invalid worker heartbeat", http.StatusBadRequest)
		return
	}
	h.scopedWorkerOperation(w, r, func(device hubDevice) {
		if node := h.getNode(device.workerID); node == nil || node.Endpoint == "" {
			http.NotFound(w, r)
			return
		}
		caps := NodeCapabilities(req)
		caps.InstanceID = ""
		if err := h.touchNode(device.workerID, caps); err != nil {
			http.Error(w, "Could not refresh worker", http.StatusServiceUnavailable)
			return
		}
		writeHubJSON(w, http.StatusOK, map[string]string{"status": "ok"})
	})
}

func (h *Hub) enrolledWorkerOffline(w http.ResponseWriter, r *http.Request) {
	if !h.accountRoute(w, r) {
		return
	}
	h.scopedWorkerOperation(w, r, func(device hubDevice) {
		if node := h.getNode(device.workerID); node == nil || node.Endpoint == "" {
			http.NotFound(w, r)
			return
		}
		h.handleNodeOffline(w, r)
	})
}

func (h *Hub) enrolledWorkerLog(w http.ResponseWriter, r *http.Request) {
	if !h.accountRoute(w, r) {
		return
	}
	var req ingestLogRequest
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 64<<10)).Decode(&req); err != nil {
		http.Error(w, "Invalid worker log", http.StatusBadRequest)
		return
	}
	h.scopedWorkerOperation(w, r, func(device hubDevice) {
		if node := h.getNode(device.workerID); node == nil || node.Endpoint == "" {
			http.NotFound(w, r)
			return
		}
		if req.NodeID != "" && req.NodeID != device.workerID {
			http.Error(w, "Worker access denied", http.StatusForbidden)
			return
		}
		req.NodeID = device.workerID
		body, _ := json.Marshal(req)
		r.Body = io.NopCloser(bytes.NewReader(body))
		h.handleIngestLog(w, r)
	})
}

func (node *Node) origin() string {
	if node.Endpoint != "" {
		return node.Endpoint
	}
	return "http://" + net.JoinHostPort(node.Host, strconv.Itoa(node.Port))
}
