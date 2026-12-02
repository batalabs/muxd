// Copyright (c) 2026 muxd.sh by Bata Labs
// SPDX-License-Identifier: MIT

package hub

import (
	"context"
	"net/http"
	"strings"
	"time"
)

// sessionRequestTimeout bounds one read of a session from its worker for a
// session page. The live relay has no timeout; its request's context ends it.
const sessionRequestTimeout = 10 * time.Second

// sessionSource is how the Hub's session pages reach one session on its
// worker. Every read goes to /api/sessions/{id} on the worker, so a source
// can only ever read the session it was resolved for.
type sessionSource struct {
	node *Node
	id   string
	// anyEndpoint lets the admin pages reach a worker without an enrolled
	// endpoint at the address it registered from, as the Sessions list does.
	anyEndpoint bool
}

// memberSessionSource reaches a session the way Your sessions does: on the
// worker's HTTPS endpoint, or this Hub's own worker on loopback.
func (h *Hub) memberSessionSource(node *Node, id string) sessionSource {
	return sessionSource{node: node, id: id}
}

// adminSessionSource reaches a session the way the Hub's Sessions list does.
func (h *Hub) adminSessionSource(node *Node, id string) sessionSource {
	return sessionSource{node: node, id: id, anyEndpoint: true}
}

// sessionWorkerURL returns the base URL of the source's worker.
func (h *Hub) sessionWorkerURL(src sessionSource) (string, error) {
	if src.anyEndpoint && src.node.Endpoint == "" {
		return src.node.origin(), nil
	}
	target, err := h.workerTarget(src.node)
	if err != nil {
		return "", err
	}
	return strings.TrimRight(target.String(), "/"), nil
}

// sessionGet reads /api/sessions/{id}{suffix} from the session's worker. A
// zero timeout leaves the read open until ctx ends, for event streams.
func (h *Hub) sessionGet(ctx context.Context, src sessionSource, suffix string, timeout time.Duration) (*http.Response, error) {
	origin, err := h.sessionWorkerURL(src)
	if err != nil {
		return nil, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, origin+"/api/sessions/"+src.id+suffix, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Authorization", "Bearer "+src.node.Token)
	return h.workerClient(timeout).Do(req)
}
