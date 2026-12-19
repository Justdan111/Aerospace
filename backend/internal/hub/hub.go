// Package hub fans messages out to every connected client without ever letting
// a slow client hold up the producer (SPEC §8).
package hub

import (
	"context"
	"errors"
	"slices"
	"sync/atomic"
)

var (
	ErrFull    = errors.New("hub: client limit reached")
	ErrStopped = errors.New("hub: stopped")
)

const (
	alertQueueSize = 64  // unread alerts a client may have before it is let go (SPEC §8)
	ringSize       = 200 // alerts kept for clients that reconnect (SPEC §7)
)

// Alert is one encoded alert. Both forms are made once, when it is published.
type Alert struct {
	Seq    uint64
	Msg    []byte
	GapMsg []byte // the same alert, marked "some alerts before this one are lost"
}

// Client is one subscriber.
//
// Telemetry and heartbeat are "slots": channels with room for exactly one
// message, where a newer message replaces an unread older one. Heartbeats have a
// slot of their own because sharing one would let a heartbeat overwrite a
// telemetry frame, and the other way round.
//
// Alerts are a real queue, because every one of them matters. Its elements are
// batches: a live alert is a batch of one, and a whole replay is a single batch.
// That keeps replay and live alerts in order, and lets a replay of up to 200
// alerts through a queue of 64.
type Client struct {
	telemetry chan []byte
	heartbeat chan []byte
	alerts    chan [][]byte
	slow      chan struct{} // closed when the alert queue overflows

	// Set once, before Register returns.
	joinedAt uint64

	// Touched by the hub's goroutine only.
	live bool   // alerts are being delivered
	from uint64 // the client has been given every alert after this one
}

// Telemetry delivers the most recent telemetry message.
func (c *Client) Telemetry() <-chan []byte { return c.telemetry }

// Heartbeat delivers the most recent heartbeat message.
func (c *Client) Heartbeat() <-chan []byte { return c.heartbeat }

// Alerts delivers alerts in order, in batches.
func (c *Client) Alerts() <-chan [][]byte { return c.alerts }

// Slow is closed when the client fell too far behind on alerts. The hub has then
// already let it go; the connection should be closed so that it can resume.
func (c *Client) Slow() <-chan struct{} { return c.slow }

// JoinedAt is the sequence number of the latest alert when the client registered.
func (c *Client) JoinedAt() uint64 { return c.joinedAt }

// Hub owns the set of clients. The set lives inside Run, so only the goroutine
// running Run can touch it and no mutex is needed; everyone else sends requests
// over channels.
type Hub struct {
	maxClients int
	register   chan registration
	unregister chan *Client
	telemetry  chan []byte
	heartbeat  chan []byte
	alert      chan Alert
	resume     chan resumption
	history    chan historyRequest
	stopped    chan struct{} // closed when Run returns
	count      atomic.Int64  // written by Run only; read by Count
	dropped    atomic.Uint64 // written by Run only; read by DroppedTelemetry
}

type registration struct {
	client *Client
	result chan error
}

// resumption asks for alerts to start flowing to a client.
type resumption struct {
	client *Client
	after  uint64
	grace  bool // the client did not ask; use the point where it joined
}

type historyRequest struct {
	after  uint64
	result chan history
}

type history struct {
	msgs   [][]byte
	latest uint64
}

// New returns a hub that accepts at most maxClients clients. Call Run to start it.
func New(maxClients int) *Hub {
	return &Hub{
		maxClients: maxClients,
		register:   make(chan registration),
		unregister: make(chan *Client),
		telemetry:  make(chan []byte),
		heartbeat:  make(chan []byte),
		alert:      make(chan Alert),
		resume:     make(chan resumption),
		history:    make(chan historyRequest),
		stopped:    make(chan struct{}),
	}
}

// Run serves requests until ctx is cancelled. Call it exactly once.
func (h *Hub) Run(ctx context.Context) {
	defer close(h.stopped)
	clients := make(map[*Client]struct{})
	remove := func(c *Client) {
		delete(clients, c) // a no-op if c is not there
		h.count.Store(int64(len(clients)))
	}
	var ring ring
	for {
		select {
		case <-ctx.Done():
			return
		case r := <-h.register:
			if len(clients) >= h.maxClients {
				r.result <- ErrFull
				continue
			}
			r.client.joinedAt = ring.latest()
			clients[r.client] = struct{}{}
			h.count.Store(int64(len(clients)))
			r.result <- nil
		case c := <-h.unregister:
			remove(c)
		case a := <-h.alert:
			ring.add(a)
			for c := range clients {
				// Clients that are not live yet will get it from the ring.
				if c.live && !c.enqueue([][]byte{a.Msg}) {
					remove(c)
				}
			}
		case r := <-h.resume:
			if _, ok := clients[r.client]; ok && !r.client.start(r, ring) {
				remove(r.client)
			}
		case r := <-h.history:
			r.result <- history{ring.between(r.after, ring.latest()), ring.latest()}
		case msg := <-h.telemetry:
			for c := range clients {
				if replace(c.telemetry, msg) {
					h.dropped.Add(1)
				}
			}
		case msg := <-h.heartbeat:
			for c := range clients {
				replace(c.heartbeat, msg)
			}
		}
	}
}

// replace puts msg in the slot, throwing away an unread older message. It reports
// whether there was one.
//
// It cannot block: the first select empties the slot if it was full, and this
// goroutine is the only sender, so nobody can refill it before the send.
func replace(slot chan []byte, msg []byte) (dropped bool) {
	select {
	case <-slot:
		dropped = true
	default:
	}
	slot <- msg
	return dropped
}

// start begins alert delivery, replaying what the client is missing. It reports
// false if the client's queue is full.
func (c *Client) start(r resumption, ring ring) bool {
	upTo := ring.latest()
	if c.live {
		if r.grace {
			return true // it resumed before the grace period ran out
		}
		upTo = c.from // it already has everything after this
	}
	// Nobody can have alerts that do not exist yet.
	after := min(r.after, ring.latest())
	if r.grace {
		after = c.joinedAt
	}
	if c.live && after >= c.from {
		return true
	}
	c.live, c.from = true, after
	missed := ring.between(after, upTo)
	return len(missed) == 0 || c.enqueue(missed)
}

// enqueue adds a batch to the client's alert queue. If the queue is full it marks
// the client as slow and returns false. It never waits, and never skips an alert
// while keeping the client: a missing alert would go unnoticed.
func (c *Client) enqueue(batch [][]byte) bool {
	select {
	case c.alerts <- batch:
		return true
	default:
		close(c.slow)
		return false
	}
}

// ring holds the most recent alerts, oldest first.
type ring []Alert

func (r *ring) add(a Alert) {
	if len(*r) == ringSize {
		*r = slices.Delete(*r, 0, 1)
	}
	*r = append(*r, a)
}

func (r ring) latest() uint64 {
	if len(r) == 0 {
		return 0
	}
	return r[len(r)-1].Seq
}

// between returns the alerts with after < seq ≤ upTo. If some of those have already
// fallen out of the ring, the first one returned is in its gap form.
func (r ring) between(after, upTo uint64) [][]byte {
	var out [][]byte
	for _, a := range r {
		if a.Seq <= after || a.Seq > upTo {
			continue
		}
		if len(out) == 0 && a.Seq != after+1 {
			out = append(out, a.GapMsg)
			continue
		}
		out = append(out, a.Msg)
	}
	return out
}

// Register adds a client, or returns ErrFull or ErrStopped.
func (h *Hub) Register(ctx context.Context) (*Client, error) {
	r := registration{
		client: &Client{
			telemetry: make(chan []byte, 1),
			heartbeat: make(chan []byte, 1),
			alerts:    make(chan [][]byte, alertQueueSize),
			slow:      make(chan struct{}),
		},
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

// PublishAlert stores an alert for later replay and queues it for every live
// client. Sequence numbers must go up by one each time.
func (h *Hub) PublishAlert(a Alert) {
	select {
	case h.alert <- a:
	case <-h.stopped:
	}
}

// Resume starts alert delivery to c with every stored alert after the given one.
//
// Alerts are held back from a new client until Resume or GoLive. Otherwise a live
// alert could reach a reconnecting client before the older ones it missed, and if
// the connection then broke, it would resume from the newer one and never learn
// of the others.
func (h *Hub) Resume(c *Client, after uint64) { h.sendResume(resumption{client: c, after: after}) }

// GoLive starts alert delivery to a client that has not asked to resume, from the
// point where it joined. It does nothing if delivery has already started.
func (h *Hub) GoLive(c *Client) { h.sendResume(resumption{client: c, grace: true}) }

func (h *Hub) sendResume(r resumption) {
	select {
	case h.resume <- r:
	case <-h.stopped:
	}
}

// AlertsAfter returns the stored alerts after the given one, and the latest
// sequence number.
func (h *Hub) AlertsAfter(after uint64) (msgs [][]byte, latest uint64) {
	req := historyRequest{after: after, result: make(chan history, 1)}
	select {
	case h.history <- req:
		res := <-req.result
		return res.msgs, res.latest
	case <-h.stopped:
		return nil, 0
	}
}

// Count returns the number of connected clients.
func (h *Hub) Count() int { return int(h.count.Load()) }

// DroppedTelemetry returns how many telemetry messages were replaced by a newer one
// before their client took them, over all clients so far.
func (h *Hub) DroppedTelemetry() uint64 { return h.dropped.Load() }
