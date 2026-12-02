// Copyright (c) 2026 muxd.sh by Bata Labs
// SPDX-License-Identifier: MIT

package roles

import (
	"context"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestHubRejection(t *testing.T) {
	for _, tc := range []struct {
		name, contentType, body, want string
	}{
		{"shows the Hub's reason", "text/plain; charset=utf-8", "Open the configured HTTPS Hub address\n", "terminal sign-in: Open the configured HTTPS Hub address"},
		{"falls back to the status for HTML", "text/html", "<p>no</p>", "(HTTP 403)"},
		{"falls back to the status for multi-line text", "text/plain", "a\nb", "(HTTP 403)"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			rec := httptest.NewRecorder()
			rec.Header().Set("Content-Type", tc.contentType)
			rec.WriteHeader(403)
			rec.WriteString(tc.body)
			err := hubRejection(rec.Result(), "terminal sign-in")
			if !strings.Contains(err.Error(), tc.want) {
				t.Errorf("hubRejection() = %q, want %q", err, tc.want)
			}
		})
	}
}

func TestAccountPostExplainsCertificateErrors(t *testing.T) {
	// The test certificate covers 127.0.0.1 but not localhost.
	server := httptest.NewTLSServer(nil)
	defer server.Close()
	for _, tc := range []struct {
		name    string
		origin  string
		trusted bool
		want    string
	}{
		{"names an address the certificate does not cover", strings.Replace(server.URL, "127.0.0.1", "localhost", 1), true, "does not cover localhost"},
		{"explains an untrusted certificate", server.URL, false, "not trusted"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			client := accountHTTPClient(server.URL)
			if tc.trusted {
				client.Transport = server.Client().Transport
			}
			_, err := accountPost(context.Background(), client, tc.origin, "/auth/device/begin", nil, "")
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("accountPost() error = %v, want %q", err, tc.want)
			}
		})
	}
}
