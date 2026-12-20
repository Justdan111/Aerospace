package api

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"strconv"
	"sync"
	"sync/atomic"
	"time"

	"geofencemonitor/backend/internal/engine"
	"geofencemonitor/backend/internal/fence"
	"geofencemonitor/backend/internal/hub"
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
	Fence          fence.Config

	// SimToken protects the scenario endpoint. Empty means there is no such
	// endpoint. SwitchScenario does the work.
	SimToken       string
	SwitchScenario func(ctx context.Context, name string, seed uint64) error
}

// Server is the HTTP and WebSocket side. It is also the engine's Sink.
type Server struct {
	cfg     Config
	started time.Time
	fence   json.RawMessage

	// Written by the engine's goroutine, read by any.
	latest    atomic.Pointer[situation]
	telemetry atomic.Pointer[received] // nil until the first frame

	control *scenarioControl // nil when there is no SimToken

	closing   chan struct{} // closed by BeginShutdown; every WebSocket handler watches it
	closeOnce sync.Once
	handlers  sync.WaitGroup // running WebSocket handlers
}

// situation is the outcome of the most recent alert. It is replaced as a whole and
// never modified, so a reader always sees a state and number that belong together.
type situation struct {
	alertSeq uint64
	state    fence.State
}

// received is the last telemetry message and when it came in.
type received struct {
	msg json.RawMessage
	at  time.Time
}

var _ engine.Sink = (*Server)(nil)

// New returns a server. The caller must also run cfg.Hub, Heartbeats, and an
// engine that has the server as its Sink.
func New(cfg Config) (*Server, error) {
	fenceJSON, err := json.Marshal(cfg.Fence)
	if err != nil {
		return nil, fmt.Errorf("api: encoding the fence: %w", err)
	}
	s := &Server{cfg: cfg, started: time.Now(), fence: fenceJSON, closing: make(chan struct{})}
	s.latest.Store(&situation{state: fence.Unknown})
	if cfg.SimToken != "" {
		if cfg.SwitchScenario == nil {
			return nil, errors.New("api: SimToken is set but SwitchScenario is not")
		}
		s.control = newScenarioControl(cfg.SimToken, cfg.SwitchScenario)
	}
	return s, nil
}

// Handler returns the routes. The method in each pattern makes the mux answer
// other methods with 405.
func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", s.handleHealthz)
	mux.HandleFunc("GET /ws", s.handleWS)
	mux.HandleFunc("GET /v1/alerts", s.handleAlerts)
	mux.HandleFunc("GET /v1/fence", func(w http.ResponseWriter, _ *http.Request) { s.writeJSON(w, s.fence) })
	mux.HandleFunc("GET /v1/state", s.handleState)
	if s.control != nil {
		// Not registered at all without a token, so it looks like any other unknown
		// path: a 404.
		mux.Handle("POST /v1/sim/scenario", s.control)
	}
	return mux
}

func (s *Server) handleHealthz(w http.ResponseWriter, _ *http.Request) {
	s.writeJSON(w, struct {
		Status     string `json:"status"`
		InstanceID string `json:"instance_id"`
		UptimeS    int64  `json:"uptime_s"`
		Clients    int    `json:"clients"`
		Dropped    uint64 `json:"dropped_telemetry"`
	}{"ok", s.cfg.InstanceID, int64(time.Since(s.started).Seconds()), s.cfg.Hub.Count(), s.cfg.Hub.DroppedTelemetry()})
}

// writeJSON sends v. If it fails the client has gone, and there is nobody to tell.
func (s *Server) writeJSON(w http.ResponseWriter, v any) {
	w.Header().Set("Content-Type", "application/json")
	if err := json.NewEncoder(w).Encode(v); err != nil {
		s.cfg.Log.Debug("response not sent", "err", err)
	}
}

// handleState returns the current state and the last telemetry.
//
// They are separate on purpose. If the drone goes quiet, the last telemetry still
// carries the verdict from when it arrived, while state has moved on to UNKNOWN.
// telemetry_age_ms shows how old that message is.
func (s *Server) handleState(w http.ResponseWriter, _ *http.Request) {
	now := s.latest.Load()
	body := struct {
		InstanceID     string          `json:"instance_id"`
		State          fence.State     `json:"state"`
		LatestAlertSeq uint64          `json:"latest_alert_seq"`
		TelemetryAgeMs *int64          `json:"telemetry_age_ms"`
		Telemetry      json.RawMessage `json:"telemetry"`
	}{InstanceID: s.cfg.InstanceID, State: now.state, LatestAlertSeq: now.alertSeq}
	if last := s.telemetry.Load(); last != nil {
		age := time.Since(last.at).Milliseconds()
		body.TelemetryAgeMs, body.Telemetry = &age, last.msg
	}
	s.writeJSON(w, body)
}

// handleAlerts returns the stored alerts after ?since=SEQ, or all of them.
func (s *Server) handleAlerts(w http.ResponseWriter, r *http.Request) {
	var since uint64
	if raw := r.URL.Query().Get("since"); raw != "" {
		var err error
		if since, err = strconv.ParseUint(raw, 10, 64); err != nil {
			http.Error(w, "since must be a whole number, 0 or more", http.StatusBadRequest)
			return
		}
	}
	msgs, latest := s.cfg.Hub.AlertsAfter(since)
	alerts := make([]json.RawMessage, len(msgs))
	for i, m := range msgs {
		alerts[i] = m
	}
	s.writeJSON(w, struct {
		InstanceID     string            `json:"instance_id"`
		LatestAlertSeq uint64            `json:"latest_alert_seq"`
		Alerts         []json.RawMessage `json:"alerts"`
	}{s.cfg.InstanceID, latest, alerts})
}

// Telemetry implements engine.Sink. The message is marshalled here exactly once,
// however many clients there are.
func (s *Server) Telemetry(u engine.Update) {
	if data, ok := s.encode(newTelemetry(s.cfg.DroneID, u)); ok {
		s.telemetry.Store(&received{msg: data, at: time.Now()})
		s.cfg.Hub.BroadcastTelemetry(data)
	}
}

// Alert implements engine.Sink.
func (s *Server) Alert(a engine.Alert) {
	// Before publishing, so that a client can never be told about an alert and
	// then greeted with the state from before it.
	s.latest.Store(&situation{alertSeq: a.Seq, state: a.To})

	msg, ok1 := s.encode(newAlert(s.cfg.DroneID, a, false))
	gapMsg, ok2 := s.encode(newAlert(s.cfg.DroneID, a, true))
	if ok1 && ok2 {
		s.cfg.Hub.PublishAlert(hub.Alert{Seq: a.Seq, Msg: msg, GapMsg: gapMsg})
	}
}

// Heartbeats broadcasts a heartbeat every second until ctx ends. It is separate
// from the telemetry on purpose: "the server is alive" and "the drone is talking"
// are different facts.
func (s *Server) Heartbeats(ctx context.Context) {
	ticker := time.NewTicker(heartbeatInterval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case now := <-ticker.C:
			if data, ok := s.encode(newHeartbeat(now, s.latest.Load().alertSeq)); ok {
				s.cfg.Hub.BroadcastHeartbeat(data)
			}
		}
	}
}

// encode marshals a message. JSON has no NaN or Inf, so a frame holding one fails
// here and is skipped rather than sent.
func (s *Server) encode(msg any) ([]byte, bool) {
	data, err := json.Marshal(msg)
	if err != nil {
		s.cfg.Log.Error("message not sent: encoding failed", "err", err)
		return nil, false
	}
	return data, true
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
