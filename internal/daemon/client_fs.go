// Copyright (c) 2026 muxd.sh by Bata Labs
// SPDX-License-Identifier: MIT

package daemon

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
)

// RemoteFileEntry describes a daemon-side filesystem entry.
type RemoteFileEntry struct {
	Name  string `json:"name"`
	Path  string `json:"path"`
	IsDir bool   `json:"is_dir"`
	Size  int64  `json:"size"`
}

// RemoteFileListResponse is returned by /api/fs/list.
type RemoteFileListResponse struct {
	Path    string            `json:"path"`
	Entries []RemoteFileEntry `json:"entries"`
}

// RemoteFileDownloadResponse is returned by /api/fs/download.
type RemoteFileDownloadResponse struct {
	Path string `json:"path"`
	Name string `json:"name"`
	Size int    `json:"size"`
	Data string `json:"data"` // base64
}

// ListRemoteFiles lists filesystem entries on the daemon host.
func (c *DaemonClient) ListRemoteFiles(path string) (*RemoteFileListResponse, error) {
	req, err := http.NewRequest(http.MethodGet, c.baseURL+"/api/fs/list?path="+url.QueryEscape(path), nil)
	if err != nil {
		return nil, fmt.Errorf("creating request: %w", err)
	}
	resp, err := c.do(req)
	if err != nil {
		return nil, fmt.Errorf("listing remote files: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		raw, _ := io.ReadAll(resp.Body)
		return nil, fmt.Errorf("listing remote files: HTTP %d: %s", resp.StatusCode, strings.TrimSpace(string(raw)))
	}
	var out RemoteFileListResponse
	if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
		return nil, fmt.Errorf("parsing response: %w", err)
	}
	return &out, nil
}

// DownloadRemoteFile fetches a file from daemon host and returns raw bytes.
func (c *DaemonClient) DownloadRemoteFile(path string) (name string, data []byte, err error) {
	req, err := http.NewRequest(http.MethodGet, c.baseURL+"/api/fs/download?path="+url.QueryEscape(path), nil)
	if err != nil {
		return "", nil, fmt.Errorf("creating request: %w", err)
	}
	resp, err := c.do(req)
	if err != nil {
		return "", nil, fmt.Errorf("downloading remote file: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		raw, _ := io.ReadAll(resp.Body)
		return "", nil, fmt.Errorf("downloading remote file: HTTP %d: %s", resp.StatusCode, strings.TrimSpace(string(raw)))
	}
	var out RemoteFileDownloadResponse
	if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
		return "", nil, fmt.Errorf("parsing response: %w", err)
	}
	decoded, err := base64.StdEncoding.DecodeString(out.Data)
	if err != nil {
		return "", nil, fmt.Errorf("decoding file data: %w", err)
	}
	return out.Name, decoded, nil
}

// UploadRemoteFile writes a local payload to the daemon host filesystem.
func (c *DaemonClient) UploadRemoteFile(dir, name string, data []byte) (string, error) {
	body, _ := json.Marshal(map[string]string{
		"dir":  dir,
		"name": name,
		"data": base64.StdEncoding.EncodeToString(data),
	})
	req, err := http.NewRequest(http.MethodPost, c.baseURL+"/api/fs/upload", bytes.NewReader(body))
	if err != nil {
		return "", fmt.Errorf("creating request: %w", err)
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := c.do(req)
	if err != nil {
		return "", fmt.Errorf("uploading remote file: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		raw, _ := io.ReadAll(resp.Body)
		return "", fmt.Errorf("uploading remote file: HTTP %d: %s", resp.StatusCode, strings.TrimSpace(string(raw)))
	}
	var out struct {
		Path string `json:"path"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
		return "", fmt.Errorf("parsing response: %w", err)
	}
	return out.Path, nil
}
