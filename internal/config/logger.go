// Copyright (c) 2026 muxd.sh by Bata Labs
// SPDX-License-Identifier: MIT

package config

import (
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"time"
)

// Logger writes timestamped log lines to ~/.local/share/muxd/muxd.log.
type Logger struct {
	mu        sync.Mutex
	file      *os.File
	forwarder func(level, message string)
}

// logFilePath returns the path to the muxd log file.
func logFilePath() (string, error) {
	dir, err := DataDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, "muxd.log"), nil
}

// LogPath returns the log file path (for tools to read).
func LogPath() string {
	p, err := logFilePath()
	if err != nil {
		return ""
	}
	return p
}

// NewLogger creates a logger that appends to ~/.local/share/muxd/muxd.log.
func NewLogger() *Logger {
	l := &Logger{}

	p, err := logFilePath()
	if err != nil {
		return l
	}

	f, err := os.OpenFile(p, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		return l
	}

	l.file = f
	return l
}

// Printf writes a timestamped info line to the log file and stderr, and
// forwards it to the Hub when a forwarder is set.
func (l *Logger) Printf(format string, args ...any) {
	l.write("info", "", fmt.Sprintf(format, args...))
}

// Warnf is Printf for something that went wrong but was handled, such as a
// retried request. The Hub shows it at level warn.
func (l *Logger) Warnf(format string, args ...any) {
	l.write("warn", "[warn] ", fmt.Sprintf(format, args...))
}

// Errorf is Printf for a failure. The Hub shows it at level error.
func (l *Logger) Errorf(format string, args ...any) {
	l.write("error", "[error] ", fmt.Sprintf(format, args...))
}

// write logs msg at level; tag prefixes it in the local file and on stderr.
// The levels match the Logs page filters: debug, info, warn, error.
func (l *Logger) write(level, tag, msg string) {
	if l.file != nil {
		l.mu.Lock()
		ts := time.Now().UTC().Format("2006-01-02T15:04:05Z")
		fmt.Fprintln(l.file, ts+" "+tag+msg)
		l.mu.Unlock()
	}
	fmt.Fprintln(os.Stderr, tag+msg)
	l.mu.Lock()
	forward := l.forwarder
	l.mu.Unlock()
	if forward != nil {
		go forward(level, msg)
	}
}

// Debugf writes a routine internal detail to the local log file only. It is
// not printed to stderr and not forwarded, so the Hub's Logs page keeps to
// lines worth reading. Never pass session contents.
func (l *Logger) Debugf(format string, args ...any) {
	if l.file == nil {
		return
	}
	msg := fmt.Sprintf(format, args...)
	l.mu.Lock()
	defer l.mu.Unlock()
	fmt.Fprintln(l.file, time.Now().UTC().Format("2006-01-02T15:04:05Z")+" [debug] "+msg)
}

// SetForwarder sets a callback to forward log entries to an external system (e.g. hub).
// It is safe to call while other goroutines are logging.
func (l *Logger) SetForwarder(fn func(level, message string)) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.forwarder = fn
}

// Close closes the log file.
func (l *Logger) Close() {
	if l.file != nil {
		l.file.Close()
	}
}
