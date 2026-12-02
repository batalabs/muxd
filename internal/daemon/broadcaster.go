package daemon

import (
	"sync"
	"time"
)

// BroadcastEvent represents a server-sent event for broadcasting.
type BroadcastEvent struct {
	Type      string
	Data      any
	Timestamp time.Time
}

// SessionBroadcaster manages event subscribers for a single session.
type SessionBroadcaster struct {
	mu           sync.RWMutex
	subscribers  map[chan BroadcastEvent]struct{}
	recentEvents []BroadcastEvent // Keep last 100 events for reconnection
	maxEvents    int
	running      bool // Is the session currently streaming?
}

// NewSessionBroadcaster creates a new broadcaster for a session.
func NewSessionBroadcaster() *SessionBroadcaster {
	return &SessionBroadcaster{
		subscribers:  make(map[chan BroadcastEvent]struct{}),
		recentEvents: make([]BroadcastEvent, 0, 100),
		maxEvents:    100,
	}
}

// Subscribe creates a new event channel and returns recent events for replay.
func (sb *SessionBroadcaster) Subscribe() (chan BroadcastEvent, []BroadcastEvent) {
	sb.mu.Lock()
	defer sb.mu.Unlock()

	ch := make(chan BroadcastEvent, 50) // Buffered to avoid blocking
	sb.subscribers[ch] = struct{}{}

	// Return copy of recent events
	recent := make([]BroadcastEvent, len(sb.recentEvents))
	copy(recent, sb.recentEvents)
	return ch, recent
}

// Unsubscribe removes a subscriber.
func (sb *SessionBroadcaster) Unsubscribe(ch chan BroadcastEvent) {
	sb.mu.Lock()
	defer sb.mu.Unlock()

	delete(sb.subscribers, ch)
	close(ch)
}

// Broadcast sends an event to all subscribers.
func (sb *SessionBroadcaster) Broadcast(event BroadcastEvent) {
	sb.mu.Lock()
	defer sb.mu.Unlock()

	// Store recent event
	sb.recentEvents = append(sb.recentEvents, event)
	if len(sb.recentEvents) > sb.maxEvents {
		sb.recentEvents = sb.recentEvents[len(sb.recentEvents)-sb.maxEvents:]
	}

	// Broadcast to all subscribers (non-blocking)
	for ch := range sb.subscribers {
		select {
		case ch <- event:
		default:
			// Channel full, skip (subscriber is slow)
		}
	}
}

// SetRunning updates the running state.
func (sb *SessionBroadcaster) SetRunning(running bool) {
	sb.mu.Lock()
	defer sb.mu.Unlock()
	sb.running = running
}

// IsRunning returns whether the session is currently streaming.
func (sb *SessionBroadcaster) IsRunning() bool {
	sb.mu.RLock()
	defer sb.mu.RUnlock()
	return sb.running
}

// Clear clears recent events (call when turn completes).
func (sb *SessionBroadcaster) Clear() {
	sb.mu.Lock()
	defer sb.mu.Unlock()
	sb.recentEvents = sb.recentEvents[:0]
}

// BroadcasterManager manages broadcasters for all sessions.
type BroadcasterManager struct {
	mu           sync.RWMutex
	broadcasters map[string]*SessionBroadcaster
}

// NewBroadcasterManager creates a new manager.
func NewBroadcasterManager() *BroadcasterManager {
	return &BroadcasterManager{
		broadcasters: make(map[string]*SessionBroadcaster),
	}
}

// GetOrCreate returns the broadcaster for a session.
func (bm *BroadcasterManager) GetOrCreate(sessionID string) *SessionBroadcaster {
	bm.mu.Lock()
	defer bm.mu.Unlock()

	if sb, ok := bm.broadcasters[sessionID]; ok {
		return sb
	}

	sb := NewSessionBroadcaster()
	bm.broadcasters[sessionID] = sb
	return sb
}

// Delete removes a broadcaster.
func (bm *BroadcasterManager) Delete(sessionID string) {
	bm.mu.Lock()
	defer bm.mu.Unlock()
	delete(bm.broadcasters, sessionID)
}
