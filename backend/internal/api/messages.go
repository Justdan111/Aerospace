// Package api is the HTTP and WebSocket surface of the server (SPEC §6, §9).
package api

import (
	"encoding/json"
	"time"

	"geofencemonitor/backend/internal/telemetry"
)

const (
	protocolVersion = 1
	stateUnknown    = "UNKNOWN" // the only state until the geofence engine exists (Phase 2)
)

type helloMsg struct {
	V          int             `json:"v"`
	Type       string          `json:"type"`
	InstanceID string          `json:"instance_id"`
	ServerTime time.Time       `json:"server_time"`
	TickHz     int             `json:"tick_hz"`
	Fence      json.RawMessage `json:"fence"` // TODO(Phase 2): the fence config; null until then (SPEC §6)

	LatestAlertSeq int    `json:"latest_alert_seq"`
	State          string `json:"state"`
}

func newHello(instanceID string, now time.Time, tickHz int) helloMsg {
	return helloMsg{
		V: protocolVersion, Type: "hello", InstanceID: instanceID, ServerTime: wireTime(now),
		TickHz: tickHz, State: stateUnknown,
	}
}

type telemetryMsg struct {
	V          int      `json:"v"`
	Type       string   `json:"type"`
	DroneID    string   `json:"drone_id"`
	Lat        float64  `json:"lat"`
	Lon        float64  `json:"lon"`
	RelAltM    float64  `json:"rel_alt_m"`
	VnMps      float64  `json:"vn_mps"`
	VeMps      float64  `json:"ve_mps"`
	VdMps      float64  `json:"vd_mps"`      // down-positive: a climb is negative
	HeadingDeg *float64 `json:"heading_deg"` // nil encodes as null
	Fix        int      `json:"fix"`
	Sats       int      `json:"sats"`
	State      string   `json:"state"`
	Reasons    []string `json:"reasons"`     // [] when there are none, never null
	ClearanceM *float64 `json:"clearance_m"` // null when not known; 0 would mean "on the boundary"
	TBootMs    uint32   `json:"t_boot_ms"`
	SeqTel     uint64   `json:"seq_tel"`
}

func newTelemetry(droneID string, seq uint64, f telemetry.Frame) telemetryMsg {
	return telemetryMsg{
		V: protocolVersion, Type: "telemetry", DroneID: droneID,
		Lat: f.Lat, Lon: f.Lon, RelAltM: f.RelAltM,
		VnMps: f.VNorth, VeMps: f.VEast, VdMps: f.VDown,
		HeadingDeg: f.HeadingDeg, Fix: f.Fix, Sats: f.Sats,
		State: stateUnknown, Reasons: []string{},
		TBootMs: f.TBootMs, SeqTel: seq,
	}
}

type heartbeatMsg struct {
	V              int       `json:"v"`
	Type           string    `json:"type"`
	ServerTime     time.Time `json:"server_time"`
	LatestAlertSeq int       `json:"latest_alert_seq"`
}

func newHeartbeat(now time.Time) heartbeatMsg {
	return heartbeatMsg{V: protocolVersion, Type: "heartbeat", ServerTime: wireTime(now)}
}

type pongMsg struct {
	V          int             `json:"v"`
	Type       string          `json:"type"`
	ClientTime json.RawMessage `json:"client_time"` // echoed byte for byte; only the client interprets it
	ServerTime time.Time       `json:"server_time"`
}

func newPong(clientTime json.RawMessage, now time.Time) pongMsg {
	return pongMsg{V: protocolVersion, Type: "pong", ClientTime: clientTime, ServerTime: wireTime(now)}
}

// clientMsg is everything a client can send in Phase 1.
type clientMsg struct {
	V          int             `json:"v"`
	Type       string          `json:"type"`
	ClientTime json.RawMessage `json:"client_time"`
}

// wireTime is UTC with millisecond precision, which time.Time encodes as RFC 3339.
func wireTime(t time.Time) time.Time { return t.UTC().Truncate(time.Millisecond) }
