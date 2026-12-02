// Copyright (c) 2026 muxd.sh by Bata Labs
// SPDX-License-Identifier: MIT

package hub

import (
	"crypto/sha256"
	"encoding/base64"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"regexp"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/batalabs/muxd/internal/store"
)

var (
	renderedInlineScript = regexp.MustCompile(`(?s)<script>(.*?)</script>`)
	inlineEventHandler   = regexp.MustCompile(`(?i)\son[a-z]+\s*=`)
	scriptTag            = regexp.MustCompile(`<script\b[^>]*>`)
)

// scriptAllowed reports whether csp allows script the way a browser checks
// it: the HTML parser turns CRLF and lone CR into LF before hashing.
func scriptAllowed(csp, script string) bool {
	script = strings.ReplaceAll(strings.ReplaceAll(script, "\r\n", "\n"), "\r", "\n")
	sum := sha256.Sum256([]byte(script))
	return strings.Contains(csp, "'sha256-"+base64.StdEncoding.EncodeToString(sum[:])+"'")
}

func TestBuildDashboardCSP(t *testing.T) {
	tests := []struct {
		name   string
		source string
		want   string // the script text a browser hashes
	}{
		{"hashes an LF script as written", "<script>\n  run();\n</script>", "\n  run();\n"},
		{"hashes a CRLF checkout as the browser normalizes it", "<script>\r\n  run();\r\n</script>", "\n  run();\n"},
		{"hashes a lone CR as LF", "<script>\r  run();\r</script>", "\n  run();\n"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			csp := buildDashboardCSP(fstest.MapFS{"templates/page.html": {Data: []byte(tc.source)}})
			sum := sha256.Sum256([]byte(tc.want))
			if hash := "'sha256-" + base64.StdEncoding.EncodeToString(sum[:]) + "'"; !strings.Contains(csp, hash) {
				t.Errorf("CSP %q lacks the browser hash %s", csp, hash)
			}
		})
	}
}

func TestDashboardCSP(t *testing.T) {
	csp := dashboardCSP()
	for _, directive := range []string{"default-src 'self'", "object-src 'none'", "base-uri 'none'", "frame-ancestors 'none'", "form-action 'self'"} {
		if !strings.Contains(csp, directive) {
			t.Errorf("CSP %q lacks %q", csp, directive)
		}
	}
	_, scriptSrc, found := strings.Cut(csp, "script-src ")
	scriptSrc, _, _ = strings.Cut(scriptSrc, ";")
	if !found || strings.Contains(scriptSrc, "unsafe") {
		t.Errorf("script-src must exist and not allow unsafe sources: %q", csp)
	}

	pages, err := fs.Glob(templateFS, "templates/*.html")
	if err != nil || len(pages) == 0 {
		t.Fatalf("listing templates: %v (%d found)", err, len(pages))
	}
	for _, page := range pages {
		t.Run(page, func(t *testing.T) {
			data, err := templateFS.ReadFile(page)
			if err != nil {
				t.Fatal(err)
			}
			if loc := inlineEventHandler.FindIndex(data); loc != nil {
				t.Errorf("inline event handler blocked by the CSP near %q", data[loc[0]:min(loc[0]+40, len(data))])
			}
			for _, tag := range scriptTag.FindAll(data, -1) {
				if string(tag) != "<script>" && !strings.Contains(string(tag), " src=") {
					t.Errorf("inline %s is not hashed: buildDashboardCSP only hashes bare <script> elements", tag)
				}
			}
			for _, match := range renderedInlineScript.FindAllSubmatch(data, -1) {
				if strings.Contains(string(match[1]), "{{") {
					t.Error("inline script contains a template action, so its hash changes per request")
				}
				if !scriptAllowed(csp, string(match[1])) {
					t.Error("inline script is not allowed by the CSP hash list")
				}
			}
		})
	}

	h := newTestHub(t)
	h.SetLocalMode()
	h.SetStore(store.NewStoreWithDB(h.db))
	mux := http.NewServeMux()
	h.registerRoutes(mux)
	for _, path := range []string{"/", "/sessions", "/nodes", "/workers", "/logs", "/memory", "/settings"} {
		for _, hx := range []string{"", "true"} {
			t.Run("rendered "+path+" HX-Request="+hx+" sends the CSP and its scripts match", func(t *testing.T) {
				req := httptest.NewRequest(http.MethodGet, path, nil)
				req.AddCookie(&http.Cookie{Name: "hub_token", Value: h.token})
				if hx != "" {
					req.Header.Set("HX-Request", hx)
				}
				w := httptest.NewRecorder()
				mux.ServeHTTP(w, req)
				if w.Code != http.StatusOK {
					t.Fatalf("GET %s = %d", path, w.Code)
				}
				got := w.Header().Get("Content-Security-Policy")
				if got != csp {
					t.Fatalf("GET %s CSP = %q, want %q", path, got, csp)
				}
				body := w.Body.String()
				if loc := inlineEventHandler.FindStringIndex(body); loc != nil {
					t.Errorf("rendered inline event handler blocked by the CSP near %q", body[loc[0]:min(loc[0]+40, len(body))])
				}
				for _, match := range renderedInlineScript.FindAllStringSubmatch(body, -1) {
					if !scriptAllowed(got, match[1]) {
						t.Errorf("rendered inline script not allowed by CSP: %.60q", match[1])
					}
				}
			})
		}
	}
}
