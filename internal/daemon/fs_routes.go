// Copyright (c) 2026 muxd.sh by Bata Labs
// SPDX-License-Identifier: MIT

package daemon

import (
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/batalabs/muxd/internal/tools"
)

// fsRoot returns the folder the file endpoints are confined to: the paired
// workspace on an enrolled worker, otherwise the worker's working directory,
// which is the project its agents work in.
func (s *Server) fsRoot() (string, error) {
	if s.pairedWorkspace != "" {
		return s.pairedWorkspace, nil
	}
	cwd, err := tools.Getwd()
	if err != nil {
		return "", fmt.Errorf("finding the worker's project folder: %w", err)
	}
	return cwd, nil
}

// resolveFSPath confines a client-supplied path to the project folder, with
// symlinks evaluated, and writes the error response when it is refused.
// Relative paths are taken from the project folder.
func (s *Server) resolveFSPath(w http.ResponseWriter, path string) (string, bool) {
	root, err := s.fsRoot()
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return "", false
	}
	abs, err := tools.ResolveWithin(root, path)
	if errors.Is(err, tools.ErrOutsideRoot) {
		writeJSON(w, http.StatusForbidden, map[string]string{
			"error": fmt.Sprintf("%q is outside this worker's project folder %s", path, root),
		})
		return "", false
	}
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid path: " + err.Error()})
		return "", false
	}
	if tools.IsProtectedStoragePath(abs) {
		writeJSON(w, http.StatusForbidden, map[string]string{"error": "private application storage is unavailable for transfer"})
		return "", false
	}
	return abs, true
}

func (s *Server) handleFSList(w http.ResponseWriter, r *http.Request) {
	abs, ok := s.resolveFSPath(w, strings.TrimSpace(r.URL.Query().Get("path")))
	if !ok {
		return
	}
	entries, err := os.ReadDir(abs)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	type entry struct {
		Name  string `json:"name"`
		Path  string `json:"path"`
		IsDir bool   `json:"is_dir"`
		Size  int64  `json:"size"`
	}
	out := make([]entry, 0, len(entries))
	for _, e := range entries {
		if tools.IsProtectedStoragePath(filepath.Join(abs, e.Name())) {
			continue
		}
		info, _ := e.Info()
		size := int64(0)
		if info != nil {
			size = info.Size()
		}
		out = append(out, entry{
			Name:  e.Name(),
			Path:  filepath.Join(abs, e.Name()),
			IsDir: e.IsDir(),
			Size:  size,
		})
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].IsDir != out[j].IsDir {
			return out[i].IsDir
		}
		return strings.ToLower(out[i].Name) < strings.ToLower(out[j].Name)
	})
	writeJSON(w, http.StatusOK, map[string]any{
		"path":    abs,
		"entries": out,
	})
}

func (s *Server) handleFSDownload(w http.ResponseWriter, r *http.Request) {
	path := strings.TrimSpace(r.URL.Query().Get("path"))
	if path == "" {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "path is required"})
		return
	}
	abs, ok := s.resolveFSPath(w, path)
	if !ok {
		return
	}
	info, err := os.Stat(abs)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	if !info.Mode().IsRegular() {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "path is not a regular file"})
		return
	}
	const maxDownloadBytes = 25 * 1024 * 1024
	if info.Size() > maxDownloadBytes {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "file too large (max 25MB)"})
		return
	}
	f, err := os.Open(abs)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, maxDownloadBytes+1))
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}
	if len(data) > maxDownloadBytes {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "file too large (max 25MB)"})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"path": abs,
		"name": filepath.Base(abs),
		"size": len(data),
		"data": base64.StdEncoding.EncodeToString(data),
	})
}

func (s *Server) handleFSUpload(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Dir  string `json:"dir"`
		Name string `json:"name"`
		Data string `json:"data"` // base64
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid request body"})
		return
	}
	if strings.TrimSpace(req.Name) == "" || strings.TrimSpace(req.Data) == "" {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "name and data are required"})
		return
	}
	data, err := base64.StdEncoding.DecodeString(req.Data)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid base64 data"})
		return
	}
	const maxUploadBytes = 25 * 1024 * 1024
	if len(data) > maxUploadBytes {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "file too large (max 25MB)"})
		return
	}
	name := filepath.Base(req.Name)
	if name == "." || name == ".." || name == string(filepath.Separator) {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid file name"})
		return
	}
	absDir, ok := s.resolveFSPath(w, strings.TrimSpace(req.Dir))
	if !ok {
		return
	}
	// The name may itself be a symlink leading out of the project.
	dest, ok := s.resolveFSPath(w, filepath.Join(absDir, name))
	if !ok {
		return
	}
	if err := os.MkdirAll(absDir, 0o755); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	if err := os.WriteFile(dest, data, 0o600); err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"path": dest,
		"size": len(data),
	})
}
