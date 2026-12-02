// Copyright (c) 2026 muxd.sh by Bata Labs
// SPDX-License-Identifier: MIT

package tui

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/batalabs/muxd/internal/config"
)

func defaultRuntimeLogPath() string {
	dir, err := config.DataDir()
	if err != nil {
		return ""
	}
	logDir := filepath.Join(dir, "logs")
	if err := os.MkdirAll(logDir, 0o700); err != nil {
		return ""
	}
	return filepath.Join(logDir, "runtime.log")
}

func (m Model) appendRuntimeLog(msg string) {
	if m.runtimeLogPath == "" {
		return
	}
	f, err := os.OpenFile(m.runtimeLogPath, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		return
	}
	defer f.Close()
	ts := time.Now().Format("2006-01-02 15:04:05.000")
	_, _ = fmt.Fprintf(f, "%s %s\n", ts, msg)
}

func summarizeForLog(s string) string {
	s = strings.ReplaceAll(s, "\r", " ")
	s = strings.ReplaceAll(s, "\n", " ")
	s = strings.Join(strings.Fields(s), " ")
	if len(s) > 180 {
		return s[:180] + "..."
	}
	return s
}
