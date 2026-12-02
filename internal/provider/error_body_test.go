// Copyright (c) 2026 muxd.sh by Bata Labs
// SPDX-License-Identifier: MIT

package provider

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

// countingReader serves n bytes of 'x' and records how many were read.
type countingReader struct{ left, read int }

func (c *countingReader) Read(p []byte) (int, error) {
	if c.left == 0 {
		return 0, io.EOF
	}
	n := min(len(p), c.left)
	for i := range n {
		p[i] = 'x'
	}
	c.left -= n
	c.read += n
	return n, nil
}

func TestHTTPErrorResponse_capsBodyRead(t *testing.T) {
	body := &countingReader{left: 8 << 20}
	resp := &http.Response{StatusCode: http.StatusInternalServerError, Header: http.Header{}, Body: io.NopCloser(body)}
	if err := httpErrorResponse("openai", "m", resp, nil); err == nil {
		t.Fatal("expected an error")
	}
	if body.read > maxErrorBody {
		t.Fatalf("read %d bytes of the error body, want at most %d", body.read, maxErrorBody)
	}
}

func TestFetchModels_capsErrorBody(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusBadGateway)
		_, _ = io.WriteString(w, strings.Repeat("x", 1<<20))
	}))
	t.Cleanup(srv.Close)
	prev := ollamaBaseURL
	SetOllamaBaseURL(srv.URL)
	t.Cleanup(func() { ollamaBaseURL = prev })

	_, err := (&OllamaProvider{}).FetchModels("")
	if err == nil {
		t.Fatal("expected an error")
	}
	if len(err.Error()) > maxErrorBody+64 {
		t.Fatalf("error message is %d bytes; the error body was not capped", len(err.Error()))
	}
}

func TestFetchModels_timesOut(t *testing.T) {
	release := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		select { // never answers until the test ends
		case <-release:
		case <-r.Context().Done():
		}
	}))
	t.Cleanup(func() { close(release); srv.Close() })

	prevClient := fetchModelsClient
	fetchModelsClient = &http.Client{Timeout: 200 * time.Millisecond}
	t.Cleanup(func() { fetchModelsClient = prevClient })

	tests := []struct {
		name  string
		point func(url string) func()
		p     Provider
	}{
		{"deepinfra", func(u string) func() {
			prev := deepinfraAPIBaseURL
			deepinfraAPIBaseURL = u
			return func() { deepinfraAPIBaseURL = prev }
		}, &DeepInfraProvider{}},
		{"fireworks", func(u string) func() {
			prev := fireworksAPIBaseURL
			fireworksAPIBaseURL = u
			return func() { fireworksAPIBaseURL = prev }
		}, &FireworksProvider{}},
		{"zai", func(u string) func() {
			prev := zaiAPIBaseURL
			zaiAPIBaseURL = u
			return func() { zaiAPIBaseURL = prev }
		}, &ZAIProvider{}},
		{"ollama", func(u string) func() {
			prev := ollamaBaseURL
			ollamaBaseURL = u
			return func() { ollamaBaseURL = prev }
		}, &OllamaProvider{}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			defer tc.point(srv.URL)()
			done := make(chan error, 1)
			go func() {
				_, err := tc.p.FetchModels("key")
				done <- err
			}()
			select {
			case err := <-done:
				if err == nil {
					t.Fatal("expected a timeout error")
				}
			case <-time.After(5 * time.Second):
				t.Fatal("FetchModels did not time out")
			}
		})
	}
}
