// Copyright (c) 2026 muxd.sh by Bata Labs
// SPDX-License-Identifier: MIT

package daemon

import (
	"net"
	"net/http"
	"testing"
)

func TestStart_setsHeaderAndIdleTimeouts(t *testing.T) {
	srv, _ := newTestServer(t)
	srv.SetQuiet(true)
	var got *http.Server
	srv.serve = func(hs *http.Server, _ net.Listener) error {
		got = hs
		return http.ErrServerClosed
	}
	if err := srv.Start(0); err != nil {
		t.Fatalf("Start: %v", err)
	}
	if got == nil {
		t.Fatal("serve was not called")
	}
	// A client that never finishes its headers must not hold a connection
	// forever. WriteTimeout stays unset: SSE streams and agent turns are long.
	if got.ReadHeaderTimeout <= 0 {
		t.Error("ReadHeaderTimeout is not set")
	}
	if got.IdleTimeout <= 0 {
		t.Error("IdleTimeout is not set")
	}
	if got.WriteTimeout != 0 {
		t.Errorf("WriteTimeout = %v, want 0 for streaming responses", got.WriteTimeout)
	}
}
