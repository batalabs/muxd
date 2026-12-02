// Copyright (c) 2026 muxd.sh by Bata Labs
// SPDX-License-Identifier: MIT

package hub

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"time"
)

const (
	// liveIdleWait is how long the relay waits before asking an idle
	// worker again whether the session has started a turn.
	liveIdleWait = 3 * time.Second
	// liveKeepAlive is how often an idle relay writes a comment, so the
	// browser and any proxy keep the stream open.
	liveKeepAlive = 15 * time.Second
	// maxLiveLine caps one line of the worker's event stream.
	maxLiveLine = 4 << 20
)

// liveEvent is what the relay tells the browser: a turn's status, that
// something was stored ("changed"), the reply's text as it streams
// ("delta"), and the tool a step starts ("tool", with its one-line
// summary). It never carries thinking or tool output; the page reads stored
// tool output with the conversation, which needs the same access.
type liveEvent struct {
	name    string
	running bool
	text    string // delta: the new text
	tool    string // tool: its name
	summary string // tool: the one-line summary of its input
}

// maxLiveDelta caps the text one delta event forwards.
const maxLiveDelta = 16 << 10

// liveEventFor maps a worker event and its data to what the browser is
// told. Events that persist something or end a turn say "changed".
func liveEventFor(event string, running bool, data []byte) (liveEvent, bool) {
	switch event {
	case "status":
		return liveEvent{name: "status", running: running}, true
	case "stream_done", "tool_done", "turn_done", "titled", "compacted":
		return liveEvent{name: "changed", running: true}, true
	case "done", "error":
		return liveEvent{name: "status", running: false}, true
	case "delta":
		var delta struct {
			Text string `json:"text"`
		}
		if json.Unmarshal(data, &delta) != nil || delta.Text == "" {
			return liveEvent{}, false
		}
		text, _ := clip(delta.Text, maxLiveDelta)
		return liveEvent{name: "delta", running: true, text: text}, true
	case "tool_start":
		var start struct {
			Name  string         `json:"tool_name"`
			Input map[string]any `json:"tool_input"`
		}
		if json.Unmarshal(data, &start) != nil || start.Name == "" {
			return liveEvent{}, false
		}
		return liveEvent{name: "tool", running: true, tool: start.Name, summary: toolSummary(start.Input)}, true
	}
	return liveEvent{}, false
}

// liveData is the JSON data line the browser gets for an event.
func liveData(event liveEvent) []byte {
	var value any
	switch event.name {
	case "delta":
		value = map[string]string{"text": event.text}
	case "tool":
		value = map[string]string{"name": event.tool, "summary": event.summary}
	default:
		value = map[string]bool{"running": event.running}
	}
	data, _ := json.Marshal(value)
	return data
}

// accountSessionEvents answers GET .../{workerID}/{sessionID}/events for the
// member's own session.
func (h *Hub) accountSessionEvents(w http.ResponseWriter, r *http.Request, member hubDevice) {
	src, row, _, ok := h.memberSession(w, r, member)
	if ok {
		h.relaySessionEvents(w, r, src, row.WorkerOnline)
	}
}

// relaySessionEvents streams a session's state to the browser as server-sent
// events: "status" with {"running":bool} when a turn starts or ends, and
// "changed" when the worker has stored new messages or counts, so the page
// reads them again. It follows the worker's event stream while a turn runs
// and asks again every liveIdleWait while the session is idle.
func (h *Hub) relaySessionEvents(w http.ResponseWriter, r *http.Request, src sessionSource, online bool) {
	if !online {
		http.Error(w, "The worker is offline", http.StatusServiceUnavailable)
		return
	}
	ctx, cancel := context.WithCancel(r.Context())
	defer cancel()
	go func() {
		// Server.Shutdown waits for open requests but does not cancel them.
		select {
		case <-h.done:
			cancel()
		case <-ctx.Done():
		}
	}()
	rc := http.NewResponseController(w)
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Accel-Buffering", "no")
	w.WriteHeader(http.StatusOK)
	lastWrite := time.Now()
	write := func(text string) error {
		if _, err := fmt.Fprint(w, text); err != nil {
			return err
		}
		lastWrite = time.Now()
		return rc.Flush()
	}
	send := func(event liveEvent) error {
		return write("event: " + event.name + "\ndata: " + string(liveData(event)) + "\n\n")
	}
	if write(": connected\n\n") != nil {
		return
	}
	timer := time.NewTimer(0)
	defer timer.Stop()
	<-timer.C
	seen := h.sessionMark(ctx, src)
	for {
		if err := h.followSessionRun(ctx, src, send); err != nil && ctx.Err() == nil {
			h.logf("session events: worker %s: %v", src.node.ID, err)
		}
		if ctx.Err() != nil {
			return
		}
		// A turn short enough to start and end between two looks still
		// changes what the worker reports about the session.
		if mark := h.sessionMark(ctx, src); mark != "" && mark != seen {
			if seen != "" && send(liveEvent{name: "changed"}) != nil {
				return
			}
			seen = mark
		}
		if time.Since(lastWrite) >= liveKeepAlive && write(": idle\n\n") != nil {
			return
		}
		timer.Reset(liveIdleWait)
		select {
		case <-ctx.Done():
			return
		case <-timer.C:
		}
	}
}

// sessionMark summarizes what the worker reports about a session, so the
// relay can tell that it changed. It is empty when the worker does not say.
func (h *Hub) sessionMark(ctx context.Context, src sessionSource) string {
	sess, err := h.workerSession(ctx, src)
	if err != nil {
		return ""
	}
	return fmt.Sprintf("%d/%d/%d/%s/%s", sess.MessageCount, sess.InputTokens, sess.OutputTokens, sess.UpdatedAt.Format(time.RFC3339Nano), sess.Title)
}

// followSessionRun reads the worker's event stream for one connection. The
// worker answers an idle session with its status and closes; a running one
// stays open until the turn ends. Events replayed for a session that is not
// running are ignored, so an idle session sends nothing.
func (h *Hub) followSessionRun(ctx context.Context, src sessionSource, send func(liveEvent) error) error {
	resp, err := h.sessionGet(ctx, src, "/events", 0)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("worker answered %d", resp.StatusCode)
	}
	scanner := bufio.NewScanner(resp.Body)
	scanner.Buffer(make([]byte, 0, 64<<10), maxLiveLine)
	var event string
	var data []byte
	running, announced := false, false
	for scanner.Scan() {
		line := scanner.Text()
		switch {
		case strings.HasPrefix(line, "event:"):
			event = strings.TrimSpace(strings.TrimPrefix(line, "event:"))
		case strings.HasPrefix(line, "data:"):
			data = []byte(strings.TrimSpace(strings.TrimPrefix(line, "data:")))
			if event == "status" {
				var status struct {
					Running bool `json:"running"`
				}
				if json.Unmarshal(data, &status) == nil {
					running = status.Running
				}
			}
		case line == "":
			out, ok := liveEventFor(event, running, data)
			event, data = "", nil
			if !ok || (!running && !announced) {
				continue
			}
			if out.name == "status" && !out.running {
				running = false
			}
			if err := send(out); err != nil {
				return err
			}
			announced = true
		}
	}
	return scanner.Err()
}
