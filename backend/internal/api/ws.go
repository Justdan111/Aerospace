package api

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"sync"
	"time"

	"geofencemonitor/backend/internal/hub"

	"github.com/coder/websocket"
)

const (
	readLimit    = 4096 // bytes per client message; larger closes with 1009 (SPEC §6)
	writeTimeout = 5 * time.Second

	// A client has to answer a WebSocket ping now and then. Writes alone do not show
	// that nobody is reading: they succeed until the network buffers are full, and
	// with our few kilobytes per second that can take many minutes.
	pingEvery   = 10 * time.Second
	pongTimeout = 10 * time.Second

	messagesPerSecond = 10 // from one client, WebSocket pings included (SPEC §8)

	// resumeGrace is how long a new client has to send resume before it is taken
	// for one that will not. Its alerts are held back until then (see hub.Resume).
	resumeGrace = time.Second

	statusSlowConsumer websocket.StatusCode = 4001 // SPEC §6
)

// handleWS serves one client with three goroutines: this one writes every message, a
// second one does every read, and a third checks that the client still answers.
func (s *Server) handleWS(w http.ResponseWriter, r *http.Request) {
	s.handlers.Add(1)
	defer s.handlers.Done()

	select {
	case <-s.closing:
		http.Error(w, "server is shutting down", http.StatusServiceUnavailable)
		return
	default:
	}

	// Take a place in the hub before upgrading: after the upgrade it is too late
	// to answer with a 503.
	client, err := s.cfg.Hub.Register(r.Context())
	if err != nil {
		if errors.Is(err, hub.ErrFull) {
			s.cfg.Log.Warn("client refused: limit reached", "remote", r.RemoteAddr)
		}
		http.Error(w, "no capacity", http.StatusServiceUnavailable)
		return
	}
	defer s.cfg.Hub.Unregister(client)

	limit := &limiter{flooded: make(chan struct{})}
	conn, err := websocket.Accept(w, r, &websocket.AcceptOptions{
		OriginPatterns: s.cfg.OriginPatterns,
		// The library answers pings by itself, so readLoop never sees them.
		OnPingReceived: func(context.Context, []byte) bool { return limit.allow(time.Now()) },
	})
	if err != nil {
		s.cfg.Log.Warn("websocket handshake failed", "remote", r.RemoteAddr, "err", err)
		return // Accept has already written the error response
	}
	conn.SetReadLimit(readLimit)
	s.cfg.Log.Info("client connected", "remote", r.RemoteAddr)

	// Not r.Context(): Accept's documentation warns against using it after the
	// upgrade. And not a context that shutdown cancels: cancelling a Read kills
	// the socket at once, so the client would never see close code 1001.
	ctx, cancel := context.WithCancel(context.Background())
	replies := make(chan []byte)
	readerDone := make(chan error, 1)
	go func() { readerDone <- s.readLoop(ctx, conn, client, limit, replies) }()
	silent := make(chan struct{})
	var pinger sync.WaitGroup
	pinger.Go(func() { checkAnswers(ctx, conn, silent) })

	reason := s.writeLoop(conn, client, replies, readerDone, limit.flooded, silent)

	// Leave nothing behind: CloseNow frees the socket (a no-op if it is already
	// closed) and cancel releases the reader if it is waiting to hand over a reply.
	conn.CloseNow()
	cancel()
	pinger.Wait()
	if reason == nil {
		reason = <-readerDone
	}
	s.cfg.Log.Info("client disconnected", "remote", r.RemoteAddr, "reason", reason)
}

// writeLoop sends hello and then whatever is ready, alerts first, until the client
// goes away, misbehaves, falls too far behind, or the server shuts down. It returns the
// reader's error if that is why it stopped, and nil if the reader still has to be
// waited for.
func (s *Server) writeLoop(conn *websocket.Conn, client *hub.Client, replies <-chan []byte, readerDone <-chan error, flooded, silent <-chan struct{}) error {
	hello, ok := s.encode(newHello(s.cfg.InstanceID, time.Now(), s.cfg.TickHz, s.cfg.Fence, client.JoinedAt(), s.latest.Load().state))
	if !ok {
		return nil
	}
	batch := [][]byte{hello}
	grace := time.NewTimer(resumeGrace)
	defer grace.Stop()
	for {
		for _, msg := range batch {
			if err := write(conn, msg); err != nil {
				s.cfg.Log.Info("write failed, dropping client", "err", err)
				return nil
			}
		}
		batch = nil

		// A select with several ready cases picks one at random, so on its own it
		// cannot give alerts priority. This first one can: it takes an alert if
		// there is one and moves on at once if there is not.
		select {
		case <-s.closing: // not after a long replay
		case batch = <-client.Alerts():
			continue
		default:
		}

		select {
		case <-s.closing:
			conn.Close(websocket.StatusGoingAway, "server restarting")
			return nil
		case err := <-readerDone:
			return err
		case <-client.Slow():
			// Best effort (SPEC §6): if a write is already stuck, the client only
			// sees the connection break.
			s.cfg.Log.Info("client too slow for alerts, closing it")
			conn.Close(statusSlowConsumer, "slow consumer")
			return nil
		case <-silent:
			s.cfg.Log.Info("client does not answer pings, closing it")
			conn.Close(statusSlowConsumer, "no answer to ping")
			return nil
		case <-flooded:
			s.cfg.Log.Warn("client sends too many messages, closing it")
			conn.Close(websocket.StatusPolicyViolation, "too many messages")
			return nil
		case <-grace.C:
			s.cfg.Hub.GoLive(client)
		case batch = <-client.Alerts():
		case msg := <-replies:
			batch = [][]byte{msg}
		case msg := <-client.Heartbeat():
			batch = [][]byte{msg}
		case msg := <-client.Telemetry():
			batch = [][]byte{msg}
		}
	}
}

// checkAnswers pings the client until ctx ends, and closes silent if it does not
// answer in time.
func checkAnswers(ctx context.Context, conn *websocket.Conn, silent chan<- struct{}) {
	ticker := time.NewTicker(pingEvery)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
		pingCtx, cancel := context.WithTimeout(ctx, pongTimeout)
		err := conn.Ping(pingCtx)
		cancel()
		if err != nil {
			close(silent)
			return
		}
	}
}

var errFlood = errors.New("too many messages")

// limiter allows messagesPerSecond messages a second on average, and as many at once.
//
// It needs a lock: while the writer closes a connection it reads too, to find the
// client's close frame, and it may meet a ping while the reader handles a message.
type limiter struct {
	mu      sync.Mutex // guards tokens, last and over
	tokens  float64
	last    time.Time     // zero before the first message
	flooded chan struct{} // closed at the first message over the limit
	over    bool
}

func (l *limiter) allow(now time.Time) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.last.IsZero() {
		l.tokens = messagesPerSecond
	} else {
		l.tokens = min(messagesPerSecond, l.tokens+now.Sub(l.last).Seconds()*messagesPerSecond)
	}
	l.last = now
	if !l.over && l.tokens >= 1 {
		l.tokens--
		return true
	}
	if !l.over {
		l.over = true
		close(l.flooded)
	}
	return false
}

// write sends one message, giving the client writeTimeout to take it.
func write(conn *websocket.Conn, msg []byte) error {
	ctx, cancel := context.WithTimeout(context.Background(), writeTimeout)
	defer cancel()
	return conn.Write(ctx, websocket.MessageText, msg)
}

// readLoop reads until the connection ends, and acts on what the client sends. It
// must keep reading even when nothing is expected: the library only handles close
// and ping frames while a Read is in progress.
//
// Replies go through a channel to the writer, so that all writes are in one
// goroutine. The channel has no buffer, so a client that floods the server without
// reading the answers stops being read.
func (s *Server) readLoop(ctx context.Context, conn *websocket.Conn, client *hub.Client, limit *limiter, replies chan<- []byte) error {
	for {
		typ, data, err := conn.Read(ctx)
		if err != nil {
			return err
		}
		if !limit.allow(time.Now()) {
			<-ctx.Done() // the writer closes the connection; read nothing more until then
			return errFlood
		}
		answer := s.handleMessage(client, typ, data)
		if answer == nil {
			continue
		}
		reply, ok := s.encode(answer)
		if !ok {
			continue
		}
		select {
		case replies <- reply:
		case <-ctx.Done():
			return ctx.Err()
		}
	}
}

// handleMessage acts on one message and returns the reply, or nil if there is none.
func (s *Server) handleMessage(client *hub.Client, typ websocket.MessageType, data []byte) any {
	if typ != websocket.MessageText {
		return errUnsupported
	}
	var msg clientMsg
	if err := json.Unmarshal(data, &msg); err != nil {
		return errBadMessage
	}
	switch {
	case msg.V != protocolVersion:
		return errUnsupported
	case msg.Type == "ping":
		return newPong(msg.ClientTime, time.Now())
	case msg.Type == "resume":
		after := msg.LastAlertSeq
		if msg.InstanceID != s.cfg.InstanceID {
			// The number counts another process's alerts and means nothing here, so
			// send everything this one has (SPEC §7).
			after = 0
		}
		s.cfg.Hub.Resume(client, after)
		return nil
	default:
		return errUnsupported
	}
}
