// Copyright (c) 2026 muxd.sh by Bata Labs
// SPDX-License-Identifier: MIT

package daemon

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/batalabs/muxd/internal/store"
)

func newLocalRunFixture(t *testing.T) *Server {
	t.Helper()
	isolateQRProfile(t)
	db, err := store.OpenStore()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	return NewServer(db, "", "", "", nil, nil)
}

func TestLocalRunUsesSeparateAuthorizationAndPersistsOutput(t *testing.T) {
	srv := newLocalRunFixture(t)
	srv.localRuns.runCodex = func(_ context.Context, workspace, prompt string, out io.Writer) error {
		if prompt != "synthetic fixture" || workspace == "" {
			return errors.New("invalid fixture")
		}
		_, err := io.WriteString(out, "fixture response\n")
		return err
	}
	mux := http.NewServeMux()
	srv.registerRoutes(mux)

	for _, entry := range []struct{ peer, token string }{
		{"127.0.0.1:5000", srv.AuthToken()},
		{"192.0.2.1:5000", srv.localRunToken},
	} {
		req := httptest.NewRequest(http.MethodPost, "/api/local/runs", nil)
		req.RemoteAddr = entry.peer
		req.Header.Set("Authorization", "Bearer "+entry.token)
		res := httptest.NewRecorder()
		mux.ServeHTTP(res, req)
		if res.Code != http.StatusUnauthorized {
			t.Fatalf("unexpected local authorization status %d", res.Code)
		}
	}

	httpServer := httptest.NewServer(mux)
	defer httpServer.Close()
	defer srv.localRuns.stop(context.Background())
	client := NewDaemonClient(0)
	client.SetBaseURL(httpServer.URL)
	client.SetAuthToken(srv.localRunToken)
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	var output strings.Builder
	var id string
	if err := client.RunLocalCodex(ctx, t.TempDir(), "synthetic fixture", 2*time.Second, &output, func(value string) { id = value }); err != nil {
		t.Fatal(err)
	}
	run, err := client.LocalRunStatus(ctx, id)
	if err != nil || id == "" || run.Status != "completed" || run.Output != "fixture response\n" || run.Output != output.String() {
		t.Fatalf("unexpected local run result: %v", err)
	}
}

func TestLocalRunCancellation(t *testing.T) {
	srv := newLocalRunFixture(t)
	srv.localRuns.runCodex = func(ctx context.Context, _, _ string, out io.Writer) error {
		if _, err := io.WriteString(out, "started\n"); err != nil {
			return err
		}
		<-ctx.Done()
		return ctx.Err()
	}
	mux := http.NewServeMux()
	srv.registerRoutes(mux)
	httpServer := httptest.NewServer(mux)
	defer httpServer.Close()
	defer srv.localRuns.stop(context.Background())
	client := NewDaemonClient(0)
	client.SetBaseURL(httpServer.URL)
	client.SetAuthToken(srv.localRunToken)

	ctx, stop := context.WithTimeout(context.Background(), 4*time.Second)
	defer stop()
	var id string
	out := interruptWriter{stop}
	err := client.RunLocalCodex(ctx, t.TempDir(), "synthetic fixture", 5*time.Second, out, func(value string) { id = value })
	if id == "" || !errors.Is(err, context.Canceled) {
		t.Fatalf("run should cancel and return its ID: %v", err)
	}
	for end := time.Now().Add(2 * time.Second); time.Now().Before(end); time.Sleep(20 * time.Millisecond) {
		run, err := client.LocalRunStatus(context.Background(), id)
		if err == nil && run.Status == "cancelled" && run.Output == "started\n" {
			return
		}
	}
	t.Fatal("cancellation and partial output were not persisted")
}

type interruptWriter struct{ cancel context.CancelFunc }

func (w interruptWriter) Write(data []byte) (int, error) {
	if len(data) > 0 {
		w.cancel()
	}
	return len(data), nil
}
