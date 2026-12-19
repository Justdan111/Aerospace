package api

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"time"

	"geofencemonitor/backend/internal/hub"

	"github.com/coder/websocket"
)

const (
	readLimit    = 4096 // bytes per client message; larger closes with 1009 (SPEC §6)
	writeTimeout = 5 * time.Second
)

// handleWS serves one client with two goroutines: this one does every write, and
// a second one does every read.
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

	conn, err := websocket.Accept(w, r, &websocket.AcceptOptions{OriginPatterns: s.cfg.OriginPatterns})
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
	pongs := make(chan []byte)
	readerDone := make(chan error, 1)
	go func() { readerDone <- readLoop(ctx, conn, pongs) }()

	reason := s.writeLoop(conn, client, pongs, readerDone)

	// Leave nothing behind: CloseNow frees the socket (a no-op if it is already
	// closed) and cancel releases the reader if it is waiting to hand over a pong.
	conn.CloseNow()
	cancel()
	if reason == nil {
		reason = <-readerDone
	}
	s.cfg.Log.Info("client disconnected", "remote", r.RemoteAddr, "reason", reason)
}

// writeLoop sends hello and then whatever is ready, until the client goes away
// or the server shuts down. It returns the reader's error if that is why it
// stopped, and nil if the reader still has to be waited for.
func (s *Server) writeLoop(conn *websocket.Conn, client *hub.Client, pongs <-chan []byte, readerDone <-chan error) error {
	hello, err := json.Marshal(newHello(s.cfg.InstanceID, time.Now(), s.cfg.TickHz))
	if err != nil {
		s.cfg.Log.Error("hello encoding failed", "err", err)
		return nil
	}
	msg := hello
	for {
		if err := write(conn, msg); err != nil {
			s.cfg.Log.Info("write failed, dropping client", "err", err)
			return nil
		}
		select {
		case <-s.closing:
			conn.Close(websocket.StatusGoingAway, "server restarting")
			return nil
		case err := <-readerDone:
			return err
		case msg = <-pongs:
		case msg = <-client.Heartbeat():
		case msg = <-client.Telemetry():
		}
	}
}

// write sends one message, giving the client writeTimeout to take it.
func write(conn *websocket.Conn, msg []byte) error {
	ctx, cancel := context.WithTimeout(context.Background(), writeTimeout)
	defer cancel()
	return conn.Write(ctx, websocket.MessageText, msg)
}

// readLoop reads until the connection ends, answering pings and discarding
// everything else. It must keep reading even though it wants almost nothing:
// the library only handles close and ping frames while a Read is in progress.
//
// Pongs go through a channel to the writer, so that all writes are in one
// goroutine. The channel has no buffer, so a client that floods pings without
// reading the answers stops being read.
//
// TODO(Phase 2): handle resume, and answer unknown types with an error message.
func readLoop(ctx context.Context, conn *websocket.Conn, pongs chan<- []byte) error {
	for {
		typ, data, err := conn.Read(ctx)
		if err != nil {
			return err
		}
		var msg clientMsg
		if typ != websocket.MessageText || json.Unmarshal(data, &msg) != nil ||
			msg.V != protocolVersion || msg.Type != "ping" {
			continue
		}
		pong, err := json.Marshal(newPong(msg.ClientTime, time.Now()))
		if err != nil {
			return err
		}
		select {
		case pongs <- pong:
		case <-ctx.Done():
			return ctx.Err()
		}
	}
}
