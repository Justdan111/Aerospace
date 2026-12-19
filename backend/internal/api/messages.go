// Package api is the HTTP and WebSocket surface of the server (SPEC §6, §9).
package api

import (
	"encoding/json"
	"time"

	"geofencemonitor/backend/internal/engine"
	"geofencemonitor/backend/internal/fence"
)

const protocolVersion = 1

type helloMsg struct {
	V              int          `json:"v"`
	Type           string       `json:"type"`
	InstanceID     string       `json:"instance_id"`
	ServerTime     time.Time    `json:"server_time"`
	TickHz         int          `json:"tick_hz"`
	Fence          fence.Config `json:"fence"`
	LatestAlertSeq uint64       `json:"latest_alert_seq"`
	State          fence.State  `json:"state"`
}

func newHello(instanceID string, now time.Time, tickHz int, f fence.Config, latestAlert uint64, state fence.State) helloMsg {
	return helloMsg{
		V: protocolVersion, Type: "hello", InstanceID: instanceID, ServerTime: wireTime(now),
		TickHz: tickHz, Fence: f, LatestAlertSeq: latestAlert, State: state,
	}
}

// verdict is embedded in the messages that carry the engine's opinion. Its fields
// appear in their JSON as if they were declared there.
type verdict struct {
	Reasons    []fence.Reason `json:"reasons"`     // [] when there are none, never null
	ClearanceM *float64       `json:"clearance_m"` // null while UNKNOWN; 0 would mean "on the boundary"
}

func newVerdict(v engine.Verdict) verdict {
	return verdict{Reasons: v.Reasons, ClearanceM: v.ClearanceM}
}

type telemetryMsg struct {
	V          int         `json:"v"`
	Type       string      `json:"type"`
	DroneID    string      `json:"drone_id"`
	Lat        float64     `json:"lat"`
	Lon        float64     `json:"lon"`
	RelAltM    float64     `json:"rel_alt_m"`
	VnMps      float64     `json:"vn_mps"`
	VeMps      float64     `json:"ve_mps"`
	VdMps      float64     `json:"vd_mps"`      // down-positive: a climb is negative
	HeadingDeg *float64    `json:"heading_deg"` // nil encodes as null
	Fix        int         `json:"fix"`
	Sats       int         `json:"sats"`
	State      fence.State `json:"state"`
	verdict
	TBootMs uint32 `json:"t_boot_ms"`
	SeqTel  uint64 `json:"seq_tel"`
}

func newTelemetry(droneID string, u engine.Update) telemetryMsg {
	f := u.Frame
	return telemetryMsg{
		V: protocolVersion, Type: "telemetry", DroneID: droneID,
		Lat: f.Lat, Lon: f.Lon, RelAltM: f.RelAltM,
		VnMps: f.VNorth, VeMps: f.VEast, VdMps: f.VDown,
		HeadingDeg: f.HeadingDeg, Fix: f.Fix, Sats: f.Sats,
		State: u.State, verdict: newVerdict(u.Verdict),
		TBootMs: f.TBootMs, SeqTel: u.Seq,
	}
}

// alertMsg is SPEC §5.2.
type alertMsg struct {
	V       int         `json:"v"`
	Type    string      `json:"type"`
	Seq     uint64      `json:"seq"`
	DroneID string      `json:"drone_id"`
	From    fence.State `json:"from"`
	To      fence.State `json:"to"`
	verdict
	Lat        float64   `json:"lat"`
	Lon        float64   `json:"lon"`
	RelAltM    float64   `json:"rel_alt_m"`
	TBootMs    uint32    `json:"t_boot_ms"`
	ServerTime time.Time `json:"server_time"`   // of the change; clients only show it
	Gap        bool      `json:"gap,omitempty"` // alerts before this one are lost (SPEC §7)
}

func newAlert(droneID string, a engine.Alert, gap bool) alertMsg {
	return alertMsg{
		V: protocolVersion, Type: "alert", Seq: a.Seq, DroneID: droneID,
		From: a.From, To: a.To, verdict: newVerdict(a.Verdict),
		Lat: a.Lat, Lon: a.Lon, RelAltM: a.RelAltM, TBootMs: a.TBootMs,
		ServerTime: wireTime(a.At), Gap: gap,
	}
}

type heartbeatMsg struct {
	V              int       `json:"v"`
	Type           string    `json:"type"`
	ServerTime     time.Time `json:"server_time"`
	LatestAlertSeq uint64    `json:"latest_alert_seq"`
}

func newHeartbeat(now time.Time, latestAlert uint64) heartbeatMsg {
	return heartbeatMsg{V: protocolVersion, Type: "heartbeat", ServerTime: wireTime(now), LatestAlertSeq: latestAlert}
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

type errorMsg struct {
	V       int    `json:"v"`
	Type    string `json:"type"`
	Code    string `json:"code"`
	Message string `json:"message"`
}

var (
	errUnsupported = errorMsg{protocolVersion, "error", "unsupported", "unknown message type or protocol version"}
	errBadMessage  = errorMsg{protocolVersion, "error", "bad_message", "message could not be understood"}
)

// clientMsg has the fields of every message a client can send; Type says which of
// them matter.
type clientMsg struct {
	V            int             `json:"v"`
	Type         string          `json:"type"`
	ClientTime   json.RawMessage `json:"client_time"`    // ping
	InstanceID   string          `json:"instance_id"`    // resume
	LastAlertSeq uint64          `json:"last_alert_seq"` // resume
}

// wireTime is UTC with millisecond precision, which time.Time encodes as RFC 3339.
func wireTime(t time.Time) time.Time { return t.UTC().Truncate(time.Millisecond) }
