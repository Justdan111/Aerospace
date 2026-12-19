package sim

import (
	"embed"
	"encoding/json"
	"errors"
	"fmt"
	"path"
	"slices"
	"strings"
)

// The scenario files live here, and not in the repo's fixtures folder, because
// go:embed cannot reach outside the module (the same reason as fence.json).
//
//go:embed scenarios/*.json
var scenarioFiles embed.FS

// ErrUnknownScenario is returned for a name with no scenario file.
var ErrUnknownScenario = errors.New("unknown scenario")

// scenario is a scripted flight (SPEC §10): either waypoints flown at a given
// speed, or one fixed position per tick. The files also hold "notes" for the
// reader, and "run_ms" and "expect" for the engine's tests; none of those are
// read here, so the simulator cannot know what it is expected to cause.
type scenario struct {
	SpeedMps  float64    `json:"speed_mps"`
	NoiseM    float64    `json:"noise_m"` // standard deviation of the GPS error, per axis
	Loop      bool       `json:"loop"`    // fly the waypoints for ever; otherwise hover at the last one
	Waypoints []waypoint `json:"waypoints"`
	Positions []waypoint `json:"positions"` // one per tick, then hold the last
	NoFix     *window    `json:"no_fix"`    // frames arrive without a GPS fix
	NoLink    *window    `json:"no_link"`   // no frames arrive
}

// waypoint is a point to fly through.
type waypoint struct {
	Lat      float64 `json:"lat"`
	Lon      float64 `json:"lon"`
	AltM     float64 `json:"alt_m"`     // above home
	SpeedMps float64 `json:"speed_mps"` // speed towards this waypoint; 0 means the scenario's speed
}

// window is a span of flight time, including its start and excluding its end.
type window struct {
	FromMs uint32 `json:"from_ms"`
	ToMs   uint32 `json:"to_ms"`
}

func (w *window) contains(ms uint32) bool { return w != nil && ms >= w.FromMs && ms < w.ToMs }

// scenarios is filled once at start-up. A broken file is a mistake in the program
// itself, so it panics, and any test run shows it.
var scenarios = loadScenarios()

func loadScenarios() map[string]scenario {
	entries, err := scenarioFiles.ReadDir("scenarios")
	if err != nil {
		panic(err)
	}
	out := make(map[string]scenario)
	for _, e := range entries {
		data, err := scenarioFiles.ReadFile(path.Join("scenarios", e.Name()))
		if err != nil {
			panic(err)
		}
		var sc scenario
		if err := json.Unmarshal(data, &sc); err != nil {
			panic(fmt.Sprintf("scenario %s: %v", e.Name(), err))
		}
		if len(sc.Positions) == 0 && (len(sc.Waypoints) < 2 || sc.SpeedMps <= 0) {
			panic(fmt.Sprintf("scenario %s: needs positions, or two waypoints and a speed", e.Name()))
		}
		out[strings.TrimSuffix(e.Name(), ".json")] = sc
	}
	return out
}

// Scenarios returns the names of all scenarios, sorted.
func Scenarios() []string {
	names := make([]string, 0, len(scenarios))
	for name := range scenarios {
		names = append(names, name)
	}
	slices.Sort(names)
	return names
}

func findScenario(name string) (scenario, error) {
	sc, ok := scenarios[name]
	if !ok {
		return scenario{}, fmt.Errorf("%w %q", ErrUnknownScenario, name)
	}
	return sc, nil
}
