// Copyright (c) 2026 muxd.sh by Bata Labs
// SPDX-License-Identifier: MIT

package tui

import (
	"fmt"
	"net"
	"os"
	"path/filepath"
	"strings"
)

// footerWorker names where sessions run: the built-in worker, or the host of a
// remote worker or Hub.
func (m Model) footerWorker() string {
	addr := m.connectedAddr
	if addr == "" && m.Daemon != nil {
		addr = strings.TrimPrefix(strings.TrimPrefix(m.Daemon.BaseURL(), "http://"), "https://")
	}
	if addr == "" {
		return ""
	}
	host := addr
	if h, _, err := net.SplitHostPort(addr); err == nil {
		host = h
	}
	if host == "127.0.0.1" || host == "localhost" || host == "::1" {
		return "local worker"
	}
	return host
}

// shortPath shows a folder compactly: the home directory becomes ~ and long
// paths keep only their last two folders.
func shortPath(path string) string {
	if home, err := os.UserHomeDir(); err == nil && home != "" {
		if rel, err := filepath.Rel(home, path); err == nil && !strings.HasPrefix(rel, "..") {
			path = filepath.Join("~", rel)
		}
	}
	if len(path) <= 48 {
		return path
	}
	parts := strings.Split(filepath.ToSlash(path), "/")
	if len(parts) <= 3 {
		return path
	}
	return "…/" + strings.Join(parts[len(parts)-2:], "/")
}

// formatThinkingBudget renders a token budget compactly: 4096 -> "4k", 16384 -> "16k", 512 -> "512".
func formatThinkingBudget(n int) string {
	if n >= 1000 {
		return fmt.Sprintf("%dk", n/1000)
	}
	return fmt.Sprintf("%d", n)
}
