// Copyright (c) 2026 muxd.sh by Bata Labs
// SPDX-License-Identifier: MIT

package daemon

import (
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/batalabs/muxd/internal/tools"
)

// fsFixture is a worker paired to root, with a secret file in a folder outside it.
type fsFixture struct {
	srv     *Server
	mux     *http.ServeMux
	root    string
	outside string
}

func newFSFixture(t *testing.T) fsFixture {
	t.Helper()
	srv, _ := newTestServer(t)
	root, outside := t.TempDir(), t.TempDir()
	if err := os.MkdirAll(filepath.Join(root, "sub"), 0o755); err != nil {
		t.Fatal(err)
	}
	for path, data := range map[string]string{
		filepath.Join(root, "sub", "inside.txt"): "inside",
		filepath.Join(outside, "secret.txt"):     "outside-secret",
	} {
		if err := os.WriteFile(path, []byte(data), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	srv.SetPairedWorkspace(root)
	mux := http.NewServeMux()
	srv.registerRoutes(mux)
	return fsFixture{srv: srv, mux: mux, root: root, outside: outside}
}

func (f fsFixture) do(t *testing.T, method, target string, body any) *httptest.ResponseRecorder {
	t.Helper()
	var reader *strings.Reader
	if body != nil {
		raw, err := json.Marshal(body)
		if err != nil {
			t.Fatal(err)
		}
		reader = strings.NewReader(string(raw))
	} else {
		reader = strings.NewReader("")
	}
	w := httptest.NewRecorder()
	f.mux.ServeHTTP(w, newAuthedRequest(f.srv, method, target, reader))
	return w
}

// symlinkOrSkip creates a symlink, skipping where the OS refuses.
func symlinkOrSkip(t *testing.T, target, link string) {
	t.Helper()
	if err := os.Symlink(target, link); err != nil {
		t.Skipf("symlinks unavailable: %v", err)
	}
}

func TestFSList_confinedToProject(t *testing.T) {
	tests := []struct {
		name     string
		path     func(f fsFixture) string
		links    bool
		wantCode int
	}{
		{name: "default lists the project root", path: func(fsFixture) string { return "" }, wantCode: http.StatusOK},
		{name: "relative subfolder", path: func(fsFixture) string { return "sub" }, wantCode: http.StatusOK},
		{name: "absolute path inside", path: func(f fsFixture) string { return filepath.Join(f.root, "sub") }, wantCode: http.StatusOK},
		{name: "absolute path outside", path: func(f fsFixture) string { return f.outside }, wantCode: http.StatusForbidden},
		{name: "parent of the root", path: func(fsFixture) string { return ".." }, wantCode: http.StatusForbidden},
		{name: "dot-dot escape through a subfolder", path: func(fsFixture) string { return "sub/../.." }, wantCode: http.StatusForbidden},
		{name: "symlinked folder leading outside", path: func(fsFixture) string { return "out" }, links: true, wantCode: http.StatusForbidden},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			f := newFSFixture(t)
			if tc.links {
				symlinkOrSkip(t, f.outside, filepath.Join(f.root, "out"))
			}
			w := f.do(t, http.MethodGet, "/api/fs/list?path="+url.QueryEscape(tc.path(f)), nil)
			if w.Code != tc.wantCode {
				t.Fatalf("status = %d, want %d: %s", w.Code, tc.wantCode, w.Body.String())
			}
			if strings.Contains(w.Body.String(), "secret.txt") {
				t.Fatalf("listing exposed a file outside the project: %s", w.Body.String())
			}
			if tc.wantCode == http.StatusForbidden && !strings.Contains(w.Body.String(), "outside this worker's project folder") {
				t.Errorf("error does not explain the refusal: %s", w.Body.String())
			}
		})
	}
}

func TestFSList_defaultIsProjectRoot(t *testing.T) {
	f := newFSFixture(t)
	w := f.do(t, http.MethodGet, "/api/fs/list?path=.", nil)
	if w.Code != http.StatusOK {
		t.Fatalf("status = %d: %s", w.Code, w.Body.String())
	}
	var resp RemoteFileListResponse
	if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil {
		t.Fatal(err)
	}
	realRoot, err := filepath.EvalSymlinks(f.root)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.EqualFold(resp.Path, realRoot) {
		t.Fatalf("listed %q, want the project root %q", resp.Path, realRoot)
	}
	if len(resp.Entries) != 1 || resp.Entries[0].Name != "sub" {
		t.Fatalf("entries = %+v, want only sub", resp.Entries)
	}
	// The picker navigates with the returned entry paths; they must stay usable.
	w = f.do(t, http.MethodGet, "/api/fs/list?path="+url.QueryEscape(resp.Entries[0].Path), nil)
	if w.Code != http.StatusOK {
		t.Fatalf("listing a returned entry path: status %d: %s", w.Code, w.Body.String())
	}
}

func TestFSList_unpairedWorkerUsesWorkingDirectory(t *testing.T) {
	srv, _ := newTestServer(t)
	cwd, outside := t.TempDir(), t.TempDir()
	orig := tools.Getwd
	t.Cleanup(func() { tools.Getwd = orig })
	tools.Getwd = func() (string, error) { return cwd, nil }
	mux := http.NewServeMux()
	srv.registerRoutes(mux)

	tests := []struct {
		name     string
		path     string
		wantCode int
	}{
		{"working directory", ".", http.StatusOK},
		{"outside the working directory", outside, http.StatusForbidden},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			w := httptest.NewRecorder()
			mux.ServeHTTP(w, newAuthedRequest(srv, http.MethodGet, "/api/fs/list?path="+url.QueryEscape(tc.path), nil))
			if w.Code != tc.wantCode {
				t.Fatalf("status = %d, want %d: %s", w.Code, tc.wantCode, w.Body.String())
			}
		})
	}
}

func TestFSDownload_confinedToProject(t *testing.T) {
	tests := []struct {
		name     string
		path     func(f fsFixture) string
		links    bool
		wantCode int
	}{
		{name: "relative file inside", path: func(fsFixture) string { return "sub/inside.txt" }, wantCode: http.StatusOK},
		{name: "absolute file inside", path: func(f fsFixture) string { return filepath.Join(f.root, "sub", "inside.txt") }, wantCode: http.StatusOK},
		{name: "absolute file outside", path: func(f fsFixture) string { return filepath.Join(f.outside, "secret.txt") }, wantCode: http.StatusForbidden},
		{name: "dot-dot escape", path: func(f fsFixture) string {
			return filepath.Join("..", filepath.Base(f.outside), "secret.txt")
		}, wantCode: http.StatusForbidden},
		{name: "symlinked file leading outside", path: func(fsFixture) string { return "link.txt" }, links: true, wantCode: http.StatusForbidden},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			f := newFSFixture(t)
			if tc.links {
				symlinkOrSkip(t, filepath.Join(f.outside, "secret.txt"), filepath.Join(f.root, "link.txt"))
			}
			w := f.do(t, http.MethodGet, "/api/fs/download?path="+url.QueryEscape(tc.path(f)), nil)
			if w.Code != tc.wantCode {
				t.Fatalf("status = %d, want %d: %s", w.Code, tc.wantCode, w.Body.String())
			}
			if strings.Contains(w.Body.String(), base64.StdEncoding.EncodeToString([]byte("outside-secret"))) {
				t.Fatal("download returned a file outside the project")
			}
		})
	}
}

func TestFSUpload_confinedToProject(t *testing.T) {
	tests := []struct {
		name     string
		dir      func(f fsFixture) string
		links    bool
		wantCode int
		wantFile func(f fsFixture) string // where the file must land, if accepted
	}{
		{
			name: "default writes to the project root", dir: func(fsFixture) string { return "" }, wantCode: http.StatusOK,
			wantFile: func(f fsFixture) string { return filepath.Join(f.root, "up.txt") },
		},
		{
			name: "relative attachment folder is created", dir: func(fsFixture) string { return filepath.Join(".muxd", "attachments", "s1") },
			wantCode: http.StatusOK,
			wantFile: func(f fsFixture) string { return filepath.Join(f.root, ".muxd", "attachments", "s1", "up.txt") },
		},
		{name: "absolute folder outside", dir: func(f fsFixture) string { return f.outside }, wantCode: http.StatusForbidden},
		{name: "dot-dot escape", dir: func(fsFixture) string { return ".." }, wantCode: http.StatusForbidden},
		{name: "symlinked folder leading outside", dir: func(fsFixture) string { return "out" }, links: true, wantCode: http.StatusForbidden},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			f := newFSFixture(t)
			if tc.links {
				symlinkOrSkip(t, f.outside, filepath.Join(f.root, "out"))
			}
			body := map[string]string{"dir": tc.dir(f), "name": "up.txt", "data": base64.StdEncoding.EncodeToString([]byte("uploaded"))}
			w := f.do(t, http.MethodPost, "/api/fs/upload", body)
			if w.Code != tc.wantCode {
				t.Fatalf("status = %d, want %d: %s", w.Code, tc.wantCode, w.Body.String())
			}
			if _, err := os.Stat(filepath.Join(f.outside, "up.txt")); !os.IsNotExist(err) {
				t.Fatalf("upload wrote outside the project (stat err=%v)", err)
			}
			if tc.wantFile != nil {
				if data, err := os.ReadFile(tc.wantFile(f)); err != nil || string(data) != "uploaded" {
					t.Fatalf("uploaded file = %q, %v", data, err)
				}
			}
		})
	}
}

func TestFSUpload_rejectsSymlinkedFileName(t *testing.T) {
	f := newFSFixture(t)
	symlinkOrSkip(t, filepath.Join(f.outside, "secret.txt"), filepath.Join(f.root, "up.txt"))
	body := map[string]string{"dir": "", "name": "up.txt", "data": base64.StdEncoding.EncodeToString([]byte("overwrite"))}
	w := f.do(t, http.MethodPost, "/api/fs/upload", body)
	if w.Code != http.StatusForbidden {
		t.Fatalf("status = %d, want 403: %s", w.Code, w.Body.String())
	}
	if data, _ := os.ReadFile(filepath.Join(f.outside, "secret.txt")); string(data) != "outside-secret" {
		t.Fatalf("upload overwrote a file outside the project: %q", data)
	}
}
