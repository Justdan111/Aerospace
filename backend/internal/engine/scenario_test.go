package engine

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"geofencemonitor/backend/internal/fence"
	"geofencemonitor/backend/internal/sim"
	"geofencemonitor/backend/internal/telemetry"
)

// expectation is one entry of a scenario file's "expect" list. The simulator
// ignores that list; only this test reads it.
type expectation struct {
	AtMs    int64          `json:"at_ms"` // since the start of the flight
	From    fence.State    `json:"from"`
	To      fence.State    `json:"to"`
	Reasons []fence.Reason `json:"reasons"`
}

// Every SPEC §10 scenario, through the real simulator and the real engine.
func TestScenarios(t *testing.T) {
	paths, err := filepath.Glob(filepath.Join("..", "sim", "scenarios", "*.json"))
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, path := range paths {
		names = append(names, strings.TrimSuffix(filepath.Base(path), ".json"))
	}
	if want := []string{"ceiling_breach", "east_breach", "exclusion_entry", "gps_dropout", "jitter_hover", "link_loss", "patrol"}; !slices.Equal(names, want) {
		t.Fatalf("scenario files %v, SPEC §10 lists %v", names, want)
	}
	for i, name := range names {
		t.Run(name, func(t *testing.T) {
			data, err := os.ReadFile(paths[i])
			if err != nil {
				t.Fatal(err)
			}
			var file struct {
				RunMs  int64         `json:"run_ms"`
				Expect []expectation `json:"expect"`
			}
			if err := json.Unmarshal(data, &file); err != nil {
				t.Fatal(err)
			}
			rec := fly(t, name, time.Duration(file.RunMs)*time.Millisecond)

			var got []expectation
			for i, a := range rec.Alerts() {
				got = append(got, expectation{rec.At()[i].Milliseconds(), a.From, a.To, a.Reasons})
			}
			if !slices.EqualFunc(got, file.Expect, func(a, b expectation) bool {
				return a.AtMs == b.AtMs && a.From == b.From && a.To == b.To && slices.Equal(a.Reasons, b.Reasons)
			}) {
				t.Errorf("transitions\n got %+v\nwant %+v", got, file.Expect)
			}
		})
	}
}

// fly runs a scenario through the engine for d of simulated time.
func fly(t *testing.T, name string, d time.Duration) *recorder {
	t.Helper()
	fc, err := fence.Demo()
	if err != nil {
		t.Fatal(err)
	}
	var rec *recorder
	synctest.Test(t, func(t *testing.T) {
		src, err := sim.New(sim.Config{Scenario: name, Seed: 42, TickHz: 5, Clock: sim.SystemClock{}})
		if err != nil {
			t.Fatal(err)
		}
		rec = &recorder{start: time.Now()}
		frames := make(chan telemetry.Frame)
		go src.Run(t.Context(), frames)
		go New(fc, rec, nil).Run(t.Context(), frames)
		synctest.Sleep(d)
	})
	return rec
}

// The SPEC §5.1 table, tick by tick, on the real fence in real coordinates.
func TestEastBreachMatchesTheSpecTable(t *testing.T) {
	type row struct {
		tick      int
		clearance float64
		from, to  fence.State
	}
	want := []row{
		{2, 70, fence.Unknown, fence.Inside},
		{20, 40, fence.Inside, fence.Warning},
		{41, -2, fence.Warning, fence.Breach},
		{89, 18, fence.Breach, fence.Warning},
		{105, 50, fence.Warning, fence.Inside},
	}
	alerts := fly(t, "east_breach", 30*time.Second).Alerts()
	if len(alerts) != len(want) {
		t.Fatalf("%d alerts, want %d", len(alerts), len(want))
	}
	for i, a := range alerts {
		tick := int(a.TBootMs)/200 - 1
		t.Logf("tick %3d  clearance %8.3f  %s → %s", tick, *a.ClearanceM, a.From, a.To)
		w := want[i]
		if tick != w.tick || a.From != w.from || a.To != w.to || *a.ClearanceM < w.clearance-0.02 || *a.ClearanceM > w.clearance+0.02 {
			t.Errorf("alert %d: tick %d clearance %.3f %s → %s, want %+v", i, tick, *a.ClearanceM, a.From, a.To, w)
		}
	}
}

// What the phone showed in Phase 4: switching scenario on a running server flashed
// UNKNOWN and buzzed. Through the real simulator and engine, a switch from patrol to
// east_breach must go INSIDE → WARNING → BREACH with no UNKNOWN in between.
func TestScenarioSwitchGivesNoUnknown(t *testing.T) {
	fc, err := fence.Demo()
	if err != nil {
		t.Fatal(err)
	}
	synctest.Test(t, func(t *testing.T) {
		src, err := sim.New(sim.Config{Scenario: "patrol", Seed: 42, TickHz: 5, Clock: sim.SystemClock{}})
		if err != nil {
			t.Fatal(err)
		}
		rec := &recorder{start: time.Now()}
		frames := make(chan telemetry.Frame)
		go src.Run(t.Context(), frames)
		go New(fc, rec, nil).Run(t.Context(), frames)
		synctest.Sleep(10 * time.Second)
		if err := src.Switch(t.Context(), "east_breach", 42); err != nil {
			t.Fatal(err)
		}
		synctest.Sleep(10 * time.Second)
		got := transitions(rec.Alerts())
		want := []fence.Transition{
			{From: fence.Unknown, To: fence.Inside}, // the start of the server, not the switch
			{From: fence.Inside, To: fence.Warning},
			{From: fence.Warning, To: fence.Breach},
		}
		if !slices.Equal(got, want) {
			t.Errorf("transitions %v, want %v", got, want)
		}
	})
}
