package api

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"testing"
	"time"

	"geofencemonitor/backend/internal/engine"
	"geofencemonitor/backend/internal/fence"
	"geofencemonitor/backend/internal/telemetry"
)

var goldenTime = time.Date(2026, 12, 19, 15, 4, 5, 123_000_000, time.UTC)

func goldenFrame() telemetry.Frame {
	heading := 72.5
	return telemetry.Frame{
		TBootMs: 201500, Lat: 9.0774, Lon: 7.4041, RelAltM: 50,
		VNorth: 3, VEast: 9.5, VDown: -0.38, HeadingDeg: &heading, Fix: 3, Sats: 14,
	}
}

func readGolden(t *testing.T, name string) []byte {
	t.Helper()
	b, err := os.ReadFile(filepath.Join("..", "..", "..", "fixtures", "protocol", name))
	if err != nil {
		t.Fatal(err)
	}
	return b
}

// The golden files are shared with the app's TypeScript tests in Phase 3. The
// comparison is on parsed values, so whitespace and key order do not matter.
func TestMessagesMatchGoldenFiles(t *testing.T) {
	clearance := -2.0
	breach := engine.Verdict{State: fence.Breach, Reasons: []fence.Reason{fence.OutsideInclusion}, ClearanceM: &clearance}
	unknown := engine.Verdict{State: fence.Unknown, Reasons: []fence.Reason{}}

	noHeading := goldenFrame()
	noHeading.HeadingDeg = nil
	noFix := goldenFrame()
	noFix.Fix, noFix.Sats = 1, 3

	alert := engine.Alert{
		Seq: 17, From: fence.Warning, To: fence.Breach, Verdict: breach,
		Lat: 9.0774, Lon: 7.4041, RelAltM: 50, TBootMs: 201500, At: goldenTime,
	}
	lost := alert
	lost.To, lost.Verdict = fence.Unknown, unknown

	fc, err := fence.Demo()
	if err != nil {
		t.Fatal(err)
	}

	tests := []struct {
		file string
		msg  any
	}{
		{"hello.json", newHello("TESTINSTANCE", goldenTime, 5, fc.Config(), 17, fence.Breach)},
		{"telemetry.json", newTelemetry("sim-1", engine.Update{Seq: 1007, Frame: goldenFrame(), Verdict: breach})},
		{"telemetry_heading_unknown.json", newTelemetry("sim-1", engine.Update{Seq: 1007, Frame: noHeading, Verdict: breach})},
		{"telemetry_state_unknown.json", newTelemetry("sim-1", engine.Update{Seq: 1007, Frame: noFix, Verdict: unknown})},
		{"alert.json", newAlert("sim-1", alert, false)},
		{"alert_gap.json", newAlert("sim-1", alert, true)},
		{"alert_unknown.json", newAlert("sim-1", lost, false)},
		{"error.json", errUnsupported},
		{"heartbeat.json", newHeartbeat(goldenTime, 17)},
		{"pong.json", newPong(json.RawMessage("1797692645123"), goldenTime)},
	}
	for _, tt := range tests {
		t.Run(tt.file, func(t *testing.T) {
			encoded, err := json.Marshal(tt.msg)
			if err != nil {
				t.Fatal(err)
			}
			var got, want map[string]any
			if err := json.Unmarshal(encoded, &got); err != nil {
				t.Fatal(err)
			}
			if err := json.Unmarshal(readGolden(t, tt.file), &want); err != nil {
				t.Fatal(err)
			}
			if !reflect.DeepEqual(got, want) {
				t.Errorf("got  %v\nwant %v", got, want)
			}
		})
	}
}
