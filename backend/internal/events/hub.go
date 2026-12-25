// Package events fans out small change notifications to connected dashboards.
package events

import (
	"encoding/json"
	"errors"
	"log/slog"
	"sync"
	"time"
)

// Event types sent to browsers. They announce that something changed; clients
// fetch the data itself over ordinary HTTP.
const (
	MetricsUpdated = "metrics.updated"
	HostStatus     = "host.status"
	HostsChanged   = "hosts.changed"
	AlertChanged   = "alert.changed"
)

// Event is one server-sent event.
type Event struct {
	Type string
	Data []byte
}

const (
	clientBuffer      = 32
	maxClientsPerUser = 10
)

// ErrFull means the connection limit is reached.
var ErrFull = errors.New("too many event stream clients")

// Client is one subscriber. C is closed when the hub drops the client.
type Client struct {
	C      chan Event
	userID string
}

// Hub is a bounded, non-blocking broadcaster.
type Hub struct {
	mu      sync.Mutex
	clients map[*Client]struct{}
	perUser map[string]int
	max     int
	closed  bool

	metricsEvery time.Duration
	lastMetrics  time.Time
}

// NewHub limits concurrent clients to max and metric refresh hints to one per
// metricsEvery, however many agents report.
func NewHub(max int, metricsEvery time.Duration) *Hub {
	return &Hub{clients: map[*Client]struct{}{}, perUser: map[string]int{}, max: max, metricsEvery: metricsEvery}
}

// Subscribe registers a client.
func (h *Hub) Subscribe(userID string) (*Client, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.closed || len(h.clients) >= h.max || h.perUser[userID] >= maxClientsPerUser {
		return nil, ErrFull
	}
	c := &Client{C: make(chan Event, clientBuffer), userID: userID}
	h.clients[c] = struct{}{}
	h.perUser[userID]++
	return c, nil
}

// Unsubscribe removes a client; it is safe to call more than once.
func (h *Hub) Unsubscribe(c *Client) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.drop(c)
}

func (h *Hub) drop(c *Client) {
	if _, ok := h.clients[c]; !ok {
		return
	}
	delete(h.clients, c)
	if h.perUser[c.userID]--; h.perUser[c.userID] <= 0 {
		delete(h.perUser, c.userID)
	}
	close(c.C)
}

// Publish sends an event to every client without blocking. A client too slow
// to drain its buffer is disconnected; it reconnects and refetches.
func (h *Hub) Publish(eventType string, data any) {
	b, err := json.Marshal(data)
	if err != nil {
		slog.Error("encode event", "type", eventType, "error", err)
		return
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	h.publish(Event{Type: eventType, Data: b})
}

func (h *Hub) publish(e Event) {
	for c := range h.clients {
		select {
		case c.C <- e:
		default:
			h.drop(c)
		}
	}
}

// NotifyMetrics hints that new samples arrived, rate limited across all hosts.
func (h *Hub) NotifyMetrics(now time.Time) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if now.Sub(h.lastMetrics) < h.metricsEvery {
		return
	}
	h.lastMetrics = now
	h.publish(Event{Type: MetricsUpdated, Data: []byte(`{"at":"` + now.UTC().Format(time.RFC3339) + `"}`)})
}

// Count returns the number of connected clients.
func (h *Hub) Count() int {
	h.mu.Lock()
	defer h.mu.Unlock()
	return len(h.clients)
}

// Close disconnects everyone and refuses new clients.
func (h *Hub) Close() {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.closed = true
	for c := range h.clients {
		h.drop(c)
	}
}
