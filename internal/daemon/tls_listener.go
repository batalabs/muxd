// Copyright (c) 2026 muxd.sh by Bata Labs
// SPDX-License-Identifier: MIT

package daemon

import (
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"net"
	"net/http"
	"time"
)

// ServeTLS serves the worker API on an extra HTTPS listener at addr, for a
// Hub that reaches this worker directly with a certificate its CA issued.
// The loopback listener from Start keeps serving terminals on this computer.
// The returned function stops the HTTPS listener.
func (s *Server) ServeTLS(addr string, config *tls.Config) (func(context.Context) error, error) {
	ln, err := net.Listen("tcp", addr)
	if err != nil {
		return nil, fmt.Errorf("listening for the Hub on %s: %w", addr, err)
	}
	server := &http.Server{Handler: s.Handler(), ReadHeaderTimeout: 10 * time.Second, IdleTimeout: 2 * time.Minute}
	go func() {
		if err := server.Serve(tls.NewListener(ln, config)); err != nil && !errors.Is(err, http.ErrServerClosed) {
			s.errorf("worker HTTPS listener: %v", err)
		}
	}()
	s.logf("serving HTTPS for the Hub on %s", addr)
	return server.Shutdown, nil
}
