package api

import (
	"context"
	"encoding/json"
	"log/slog"
	"net/http"
	"sync"
	"time"

	"geofencemonitor/backend/internal/hub"
	"geofencemonitor/backend/internal/telemetry"
)

const heartbeatInterval = time.Second

// Config is what the server needs from the outside.
type Config struct {
	Hub            *hub.Hub
	Log            *slog.Logger
	InstanceID     string // random per process, so clients can detect a restart (SPEC §7)
	TickHz         int
	DroneID        string
	OriginPatterns []string // browser origins allowed besides the server's own host
}

// Server serves /healthz and /ws.
type Server struct {
	cfg     Config
	started time.Time

	closing   chan struct{} // closed by BeginShutdown; every WebSocket handler watches it
	closeOnce sync.Once
	handlers  sync.WaitGroup // running WebSocket handlers
}

// New returns a server. The caller must also run cfg.Hub and Stream.
func New(cfg Config) *Server {
	return &Server{cfg: cfg, started: time.Now(), closing: make(chan struct{})}
}

// Handler returns the routes. The method in each pattern makes the mux answer
// other methods with 405.
func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", s.handleHealthz)
	mux.HandleFunc("GET /ws", s.handleWS)
	return mux
}

func (s *Server) handleHealthz(w http.ResponseWriter, _ *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	err := json.NewEncoder(w).Encode(struct {
		Status     string `json:"status"`
		InstanceID string `json:"instance_id"`
		UptimeS    int64  `json:"uptime_s"`
		Clients    int    `json:"clients"`
	}{"ok", s.cfg.InstanceID, int64(time.Since(s.started).Seconds()), s.cfg.Hub.Count()})
	if err != nil {
		s.cfg.Log.Debug("healthz write failed", "err", err)
	}
}

// Stream encodes frames and heartbeats and broadcasts them until ctx ends.
//
// Each message is marshalled here exactly once, however many clients there are.
//
// TODO(Phase 2): the geofence engine goes between frames and this function and
// supplies state, reasons and clearance.
func (s *Server) Stream(ctx context.Context, frames <-chan telemetry.Frame) {
	heartbeat := time.NewTicker(heartbeatInterval)
	defer heartbeat.Stop()
	var seq uint64
	for {
		select {
		case <-ctx.Done():
			return
		case f := <-frames:
			seq++
			s.publish(s.cfg.Hub.BroadcastTelemetry, newTelemetry(s.cfg.DroneID, seq, f))
		case now := <-heartbeat.C:
			s.publish(s.cfg.Hub.BroadcastHeartbeat, newHeartbeat(now))
		}
	}
}

// publish marshals msg once and hands the bytes to broadcast. JSON has no NaN or
// Inf, so a frame holding one fails here and is skipped rather than sent.
func (s *Server) publish(broadcast func([]byte), msg any) {
	data, err := json.Marshal(msg)
	if err != nil {
		s.cfg.Log.Error("message not sent: encoding failed", "err", err)
		return
	}
	broadcast(data)
}

// BeginShutdown tells every WebSocket handler to close its client with 1001 and
// refuses new clients. It does not wait; see Wait.
//
// This is needed because http.Server.Shutdown ignores WebSockets: once upgraded,
// a connection no longer belongs to the HTTP server.
func (s *Server) BeginShutdown() {
	s.closeOnce.Do(func() { close(s.closing) })
}

// Wait blocks until every WebSocket handler has returned or ctx ends. Call it
// after http.Server.Shutdown, when no new handler can start.
func (s *Server) Wait(ctx context.Context) error {
	done := make(chan struct{})
	go func() {
		s.handlers.Wait()
		close(done)
	}()
	select {
	case <-done:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}
