// Package sim is a deterministic simulated drone. The same seed, scenario and
// tick rate always produce exactly the same frames (SPEC §10).
package sim

import (
	"context"
	"errors"
	"fmt"
	"math"
	"math/rand/v2"
	"time"

	"geofencemonitor/backend/internal/telemetry"
)

const (
	metresPerDegree = 6371008.8 * math.Pi / 180 // earth radius from SPEC §2
	homeAltM        = 360.0                     // made-up field elevation above sea level
	maxTickHz       = 50
)

// Config describes a simulated flight.
type Config struct {
	Scenario string
	Seed     uint64
	TickHz   int // frames per second, 1..50
	Clock    Clock
}

// SimSource implements telemetry.Source.
type SimSource struct {
	cfg      Config
	scenario scenario
}

// Compile-time check that *SimSource satisfies the interface.
var _ telemetry.Source = (*SimSource)(nil)

// New checks cfg and returns a source ready to Run.
func New(cfg Config) (*SimSource, error) {
	sc, ok := scenarios[cfg.Scenario]
	if !ok {
		return nil, fmt.Errorf("unknown scenario %q", cfg.Scenario)
	}
	if cfg.TickHz < 1 || cfg.TickHz > maxTickHz {
		return nil, fmt.Errorf("tick rate %d Hz is outside 1..%d", cfg.TickHz, maxTickHz)
	}
	if cfg.Clock == nil {
		return nil, errors.New("clock is required")
	}
	return &SimSource{cfg: cfg, scenario: sc}, nil
}

// Run implements telemetry.Source. Each call flies the scenario from the
// beginning: all flight state is local to the call.
func (s *SimSource) Run(ctx context.Context, out chan<- telemetry.Frame) error {
	ticks, stop := s.cfg.Clock.Tick(time.Second / time.Duration(s.cfg.TickHz))
	defer stop()

	fl := newFlight(s.scenario, s.cfg.Seed, s.cfg.TickHz)
	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-ticks: // the value is ignored: frames depend on the count of ticks, never on the time
		}
		frame, err := fl.step()
		if err != nil {
			return err
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case out <- frame:
		}
	}
}

// flight is the state of one simulated flight, in metres on a flat plane
// centred on the first waypoint.
type flight struct {
	sc     scenario
	rng    *rand.Rand
	tickHz int
	tick   int
	target int // index of the waypoint being flown to
	pos    vec
	cosLat float64
}

// vec is a position or velocity: north, east, up. Up is converted to MAVLink's
// down-positive convention in exactly one place, in step.
type vec struct{ n, e, u float64 }

func newFlight(sc scenario, seed uint64, tickHz int) *flight {
	f := &flight{
		sc:     sc,
		rng:    rand.New(rand.NewPCG(seed, seed)),
		tickHz: tickHz,
		target: 1,
		cosLat: math.Cos(sc.waypoints[0].lat * math.Pi / 180),
	}
	f.pos = f.local(sc.waypoints[0])
	return f
}

// local converts a waypoint to metres from the first waypoint.
func (f *flight) local(w waypoint) vec {
	origin := f.sc.waypoints[0]
	return vec{
		n: (w.lat - origin.lat) * metresPerDegree,
		e: (w.lon - origin.lon) * metresPerDegree * f.cosLat,
		u: w.relAltM,
	}
}

// step advances the flight by one tick and returns what the drone reports.
func (f *flight) step() (telemetry.Frame, error) {
	f.tick++
	dt := 1 / float64(f.tickHz)
	stepM := f.sc.speedMps * dt

	// Closer than one step to the waypoint: turn for the next one. This cuts the
	// corner slightly and can never overshoot it.
	d, dist := f.toTarget()
	if dist < stepM {
		f.target = (f.target + 1) % len(f.sc.waypoints)
		d, dist = f.toTarget()
	}
	k := f.sc.speedMps / dist
	vel := vec{d.n * k, d.e * k, d.u * k}

	f.pos.n += vel.n * dt
	f.pos.e += vel.e * dt
	f.pos.u += vel.u * dt

	// GPS noise goes on the reported position only. Adding it to f.pos would
	// turn it into a random walk and the drone would drift away. The three
	// draws are separate statements so their order is obvious and fixed.
	noiseN := f.rng.NormFloat64() * f.sc.noiseM
	noiseE := f.rng.NormFloat64() * f.sc.noiseM
	noiseU := f.rng.NormFloat64() * f.sc.noiseM

	origin := f.sc.waypoints[0]
	wire, err := telemetry.ToWire(telemetry.Frame{
		TBootMs:    uint32(f.tick * 1000 / f.tickHz),
		Lat:        origin.lat + (f.pos.n+noiseN)/metresPerDegree,
		Lon:        origin.lon + (f.pos.e+noiseE)/(metresPerDegree*f.cosLat),
		RelAltM:    f.pos.u + noiseU,
		VNorth:     vel.n,
		VEast:      vel.e,
		VDown:      -vel.u, // climbing (positive up) is negative down
		HeadingDeg: headingFrom(vel.n, vel.e),
		Fix:        3,
		Sats:       14,
	}, homeAltM)
	if err != nil {
		return telemetry.Frame{}, fmt.Errorf("tick %d: %w", f.tick, err)
	}
	// Through the wire integers and back, so that simulated frames carry the same
	// rounding, units and signs as frames from a real autopilot.
	return telemetry.FromWire(wire)
}

// toTarget returns the vector to the current target and its length.
func (f *flight) toTarget() (vec, float64) {
	t := f.local(f.sc.waypoints[f.target])
	d := vec{t.n - f.pos.n, t.e - f.pos.e, t.u - f.pos.u}
	return d, math.Sqrt(d.n*d.n + d.e*d.e + d.u*d.u)
}

// headingFrom derives a compass heading from the ground velocity. A vehicle
// that is not moving over the ground has no direction of travel, so the answer
// is nil (unknown), not 0 (north).
func headingFrom(north, east float64) *float64 {
	if math.Hypot(north, east) < 0.1 {
		return nil
	}
	deg := math.Atan2(east, north) * 180 / math.Pi
	if deg < 0 {
		deg += 360
	}
	if deg >= 360 { // a tiny negative angle plus 360 can round up to exactly 360
		deg = 0
	}
	return &deg
}
