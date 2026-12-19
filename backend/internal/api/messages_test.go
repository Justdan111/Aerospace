package api

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"testing"
	"time"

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
	unknownHeading := goldenFrame()
	unknownHeading.HeadingDeg = nil

	tests := []struct {
		file string
		msg  any
	}{
		{"hello.json", newHello("TESTINSTANCE", goldenTime, 5)},
		{"telemetry.json", newTelemetry("sim-1", 1007, goldenFrame())},
		{"telemetry_heading_unknown.json", newTelemetry("sim-1", 1007, unknownHeading)},
		{"heartbeat.json", newHeartbeat(goldenTime)},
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
