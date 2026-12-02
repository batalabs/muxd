// Copyright (c) 2026 muxd.sh by Bata Labs
// SPDX-License-Identifier: MIT

package daemon

import (
	"bytes"
	"errors"
	"io"
	"sync"
	"sync/atomic"
	"time"
)

// ErrTurnInterrupted means a turn's event stream ended before the worker
// said the turn was over: the worker restarted or stopped, or the
// connection to it was lost. What the turn finished is saved.
var ErrTurnInterrupted = errors.New("the connection to the worker ended before this turn finished (the worker may have restarted). " +
	"Work done so far is saved; send your message again to continue")

// streamSilenceLimit is how long a turn's stream may stay silent once the
// worker has shown that it sends keepalives, about four of them.
var streamSilenceLimit = time.Minute

// streamWatch wraps a turn's event stream. Once a keepalive arrived, the
// worker is known to send one every streamKeepAlive, so a stream silent for
// streamSilenceLimit is a dead connection and is closed. A worker that
// predates keepalives is never timed out.
type streamWatch struct {
	body     io.ReadCloser
	last     atomic.Int64 // UnixNano of the last read that returned data
	armed    atomic.Bool  // a keepalive was seen
	silent   atomic.Bool  // the watch closed the stream for silence
	stop     chan struct{}
	stopOnce sync.Once
}

func watchStream(body io.ReadCloser, limit time.Duration) *streamWatch {
	w := &streamWatch{body: body, stop: make(chan struct{})}
	w.last.Store(time.Now().UnixNano())
	go w.run(limit)
	return w
}

func (w *streamWatch) Read(p []byte) (int, error) {
	n, err := w.body.Read(p)
	if n > 0 {
		w.last.Store(time.Now().UnixNano())
		if !w.armed.Load() && bytes.Contains(p[:n], []byte(": keepalive")) {
			w.armed.Store(true)
		}
	}
	return n, err
}

func (w *streamWatch) run(limit time.Duration) {
	tick := time.NewTicker(max(limit/4, 10*time.Millisecond))
	defer tick.Stop()
	for {
		select {
		case <-w.stop:
			return
		case <-tick.C:
			if w.armed.Load() && time.Since(time.Unix(0, w.last.Load())) > limit {
				w.silent.Store(true)
				_ = w.body.Close()
				return
			}
		}
	}
}

// Close stops the watch and closes the stream.
func (w *streamWatch) Close() error {
	w.stopOnce.Do(func() { close(w.stop) })
	return w.body.Close()
}

// turnEnded reports whether an event closes a turn: the worker's final
// "done", the turn's own end, or an error the client already reports.
func turnEnded(eventType string) bool {
	return eventType == "done" || eventType == "turn_done" || eventType == "error"
}
