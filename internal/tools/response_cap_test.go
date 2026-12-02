// Copyright (c) 2026 muxd.sh by Bata Labs
// SPDX-License-Identifier: MIT

package tools

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
)

// hugeBodyServer replies with size bytes of JSON-ish padding and records
// how many bytes it managed to write before the client stopped reading.
func hugeBodyServer(t *testing.T, size int) (*httptest.Server, *atomic.Int64) {
	t.Helper()
	var written atomic.Int64
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		chunk := []byte(strings.Repeat(" ", 32<<10))
		for sent := 0; sent < size; sent += len(chunk) {
			n, err := w.Write(chunk)
			written.Add(int64(n))
			if err != nil {
				return
			}
		}
	}))
	t.Cleanup(srv.Close)
	return srv, &written
}

func TestThirdPartyResponses_areCapped(t *testing.T) {
	const size = 64 << 20
	tests := []struct {
		name string
		call func(url string) error
	}{
		{name: "brave search", call: func(url string) error {
			prev := braveSearchURL
			braveSearchURL = url
			defer func() { braveSearchURL = prev }()
			_, err := braveSearch("q", 1, "key")
			return err
		}},
		{name: "textbelt send", call: func(url string) error {
			prev := smsTextURL
			smsTextURL = url
			defer func() { smsTextURL = prev }()
			_, err := textbeltSend("+15555550100", "hi", "key")
			return err
		}},
		{name: "textbelt status", call: func(url string) error {
			prev := smsStatusURL
			smsStatusURL = url + "/%s"
			defer func() { smsStatusURL = prev }()
			_, err := textbeltStatus("id")
			return err
		}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			srv, written := hugeBodyServer(t, size)
			err := tc.call(srv.URL)
			if err == nil || !strings.Contains(err.Error(), "too large") {
				t.Fatalf("err = %v, want a response-too-large error", err)
			}
			srv.CloseClientConnections()
			if got := written.Load(); got >= size {
				t.Fatalf("client read the whole %d-byte response", got)
			}
		})
	}
}
