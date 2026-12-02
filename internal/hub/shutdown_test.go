// Copyright (c) 2026 muxd.sh by Bata Labs
// SPDX-License-Identifier: MIT

package hub

import (
	"context"
	"net"
	"net/http"
	"testing"
	"time"
)

// A client that keeps a stream open must not make a stop fail or hang.
func TestShutdownServer_ClosesStreamsAfterTheGracePeriod(t *testing.T) {
	streaming := make(chan struct{})
	srv := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.(http.Flusher).Flush()
		close(streaming)
		<-r.Context().Done() // an event stream that never ends on its own
	})}
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	go func() { _ = srv.Serve(ln) }()
	go func() {
		resp, err := http.Get("http://" + ln.Addr().String() + "/")
		if err == nil {
			resp.Body.Close()
		}
	}()
	<-streaming

	ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
	defer cancel()
	done := make(chan error, 1)
	go func() { done <- shutdownServer(ctx, srv, func(string, ...any) {}) }()
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("shutdownServer = %v, want nil after closing the stream", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("shutdownServer hung on an open stream")
	}
}
