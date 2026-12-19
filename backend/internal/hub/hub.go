// Package hub fans messages out to every connected client without ever letting
// a slow client hold up the producer (SPEC §8).
package hub

import (
	"context"
	"errors"
	"sync/atomic"
)

var (
	ErrFull    = errors.New("hub: client limit reached")
	ErrStopped = errors.New("hub: stopped")
)

// Client is one subscriber. Each field is a "slot": a channel with room for
// exactly one message, where a newer message replaces an unread older one.
//
// Heartbeats have a slot of their own because sharing one would let a heartbeat
// overwrite a telemetry frame, and the other way round.
//
// TODO(Phase 2): add the bounded alert queue (capacity 64, SPEC §8). Alerts must
// never be overwritten, so they cannot use a slot.
type Client struct {
	telemetry chan []byte
	heartbeat chan []byte
}

// Telemetry delivers the most recent telemetry message.
func (c *Client) Telemetry() <-chan []byte { return c.telemetry }

// Heartbeat delivers the most recent heartbeat message.
func (c *Client) Heartbeat() <-chan []byte { return c.heartbeat }

// Hub owns the set of clients. The set lives inside Run, so only the goroutine
// running Run can touch it and no mutex is needed; everyone else sends requests
// over channels.
type Hub struct {
	maxClients int
	register   chan registration
	unregister chan *Client
	telemetry  chan []byte
	heartbeat  chan []byte
	stopped    chan struct{} // closed when Run returns
	count      atomic.Int64  // written by Run only; read by Count
}

type registration struct {
	client *Client
	result chan error
}

// New returns a hub that accepts at most maxClients clients. Call Run to start it.
func New(maxClients int) *Hub {
	return &Hub{
		maxClients: maxClients,
		register:   make(chan registration),
		unregister: make(chan *Client),
		telemetry:  make(chan []byte),
		heartbeat:  make(chan []byte),
		stopped:    make(chan struct{}),
	}
}

// Run serves requests until ctx is cancelled. Call it exactly once.
func (h *Hub) Run(ctx context.Context) {
	defer close(h.stopped)
	clients := make(map[*Client]struct{})
	for {
		select {
		case <-ctx.Done():
			return
		case r := <-h.register:
			if len(clients) >= h.maxClients {
				r.result <- ErrFull
				continue
			}
			clients[r.client] = struct{}{}
			h.count.Store(int64(len(clients)))
			r.result <- nil
		case c := <-h.unregister:
			delete(clients, c) // a no-op if c is not there
			h.count.Store(int64(len(clients)))
		case msg := <-h.telemetry:
			for c := range clients {
				replace(c.telemetry, msg)
			}
		case msg := <-h.heartbeat:
			for c := range clients {
				replace(c.heartbeat, msg)
			}
		}
	}
}

// replace puts msg in the slot, throwing away an unread older message.
//
// It cannot block: the first select empties the slot if it was full, and this
// goroutine is the only sender, so nobody can refill it before the send.
func replace(slot chan []byte, msg []byte) {
	select {
	case <-slot:
	default:
	}
	slot <- msg
}

// Register adds a client, or returns ErrFull or ErrStopped.
func (h *Hub) Register(ctx context.Context) (*Client, error) {
	r := registration{
		client: &Client{telemetry: make(chan []byte, 1), heartbeat: make(chan []byte, 1)},
		result: make(chan error, 1), // buffered, so the hub never waits for us to read it
	}
	select {
	case h.register <- r:
	case <-h.stopped:
		return nil, ErrStopped
	case <-ctx.Done():
		return nil, ctx.Err()
	}
	if err := <-r.result; err != nil {
		return nil, err
	}
	return r.client, nil
}

// Unregister removes a client. Removing it twice is harmless.
func (h *Hub) Unregister(c *Client) {
	select {
	case h.unregister <- c:
	case <-h.stopped:
	}
}

// BroadcastTelemetry gives every client msg as its latest telemetry. All clients
// share the same slice, so nobody may modify msg afterwards.
func (h *Hub) BroadcastTelemetry(msg []byte) {
	select {
	case h.telemetry <- msg:
	case <-h.stopped:
	}
}

// BroadcastHeartbeat is BroadcastTelemetry for heartbeats.
func (h *Hub) BroadcastHeartbeat(msg []byte) {
	select {
	case h.heartbeat <- msg:
	case <-h.stopped:
	}
}

// Count returns the number of connected clients.
func (h *Hub) Count() int { return int(h.count.Load()) }
