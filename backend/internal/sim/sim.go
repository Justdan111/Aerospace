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
	switches chan plan
}

// plan is a request to start a different flight.
type plan struct {
	scenario scenario
	seed     uint64
}

// Compile-time check that *SimSource satisfies the interface.
var _ telemetry.Source = (*SimSource)(nil)

// New checks cfg and returns a source ready to Run.
func New(cfg Config) (*SimSource, error) {
	sc, err := findScenario(cfg.Scenario)
	if err != nil {
		return nil, err
	}
	if cfg.TickHz < 1 || cfg.TickHz > maxTickHz {
		return nil, fmt.Errorf("tick rate %d Hz is outside 1..%d", cfg.TickHz, maxTickHz)
	}
	if cfg.Clock == nil {
		return nil, errors.New("clock is required")
	}
	return &SimSource{cfg: cfg, scenario: sc, switches: make(chan plan)}, nil
}

// Switch makes a running source abandon its flight and start another from the
// beginning. The vehicle clock goes on, as for a drone that stays switched on. The
// drone jumps to the new starting point, so the first frame of the new flight is
// marked NewTrack: an operator moved it, it is not a data fault (SPEC §5.3). Switch
// waits for Run to pick up the request, or for ctx to end.
func (s *SimSource) Switch(ctx context.Context, name string, seed uint64) error {
	sc, err := findScenario(name)
	if err != nil {
		return err
	}
	select {
	case s.switches <- plan{sc, seed}:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

// Run implements telemetry.Source. Each call flies the scenario from the
// beginning: all flight state is local to the call.
func (s *SimSource) Run(ctx context.Context, out chan<- telemetry.Frame) error {
	ticks, stop := s.cfg.Clock.Tick(time.Second / time.Duration(s.cfg.TickHz))
	defer stop()

	var bootMs uint32 // when the current flight began, on the vehicle's clock
	var flownMs uint32
	newTrack := false // the next frame sent is the first of a switched-to flight
	fl := newFlight(s.scenario, s.cfg.Seed, s.cfg.TickHz)
	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case p := <-s.switches:
			bootMs += flownMs
			flownMs = 0
			fl = newFlight(p.scenario, p.seed, s.cfg.TickHz)
			newTrack = true
			continue
		case <-ticks: // the value is ignored: frames depend on the count of ticks, never on the time
		}
		frame, err := fl.step()
		if err != nil {
			return err
		}
		flownMs = frame.TBootMs // a flight counts from its own start
		if fl.sc.NoLink.contains(flownMs) {
			continue // the drone flies on, but nobody hears from it
		}
		frame.TBootMs += bootMs
		frame.NewTrack = newTrack
		select {
		case <-ctx.Done():
			return ctx.Err()
		case out <- frame:
			newTrack = false
		}
	}
}

// flight is the state of one simulated flight, in metres on a flat plane
// centred on origin.
type flight struct {
	sc     scenario
	origin waypoint
	rng    *rand.Rand
	tickHz int
	tick   int
	target int // index of the waypoint being flown to
	done   bool
	pos    vec
	cosLat float64
}

// vec is a position or velocity: north, east, up. Up is converted to MAVLink's
// down-positive convention in exactly one place, in step.
type vec struct{ n, e, u float64 }

func newFlight(sc scenario, seed uint64, tickHz int) *flight {
	origin := append(sc.Positions, sc.Waypoints...)[0] // whichever kind this scenario uses
	f := &flight{
		sc:     sc,
		origin: origin,
		rng:    rand.New(rand.NewPCG(seed, seed)),
		tickHz: tickHz,
		target: 1,
		cosLat: math.Cos(origin.Lat * math.Pi / 180),
	}
	f.pos = f.local(origin)
	return f
}

// local converts a waypoint to metres from origin.
func (f *flight) local(w waypoint) vec {
	return vec{
		n: (w.Lat - f.origin.Lat) * metresPerDegree,
		e: (w.Lon - f.origin.Lon) * metresPerDegree * f.cosLat,
		u: w.AltM,
	}
}

// move advances the position by one tick and returns the velocity used.
func (f *flight) move() vec {
	if len(f.sc.Positions) > 0 {
		f.pos = f.local(f.sc.Positions[min(f.tick, len(f.sc.Positions))-1])
		return vec{}
	}
	dt := 1 / float64(f.tickHz)

	// Closer than one step to the waypoint: turn for the next one. This cuts the
	// corner slightly and can never overshoot it.
	d, dist, speed := f.toTarget()
	if !f.done && dist < speed*dt {
		if f.target == len(f.sc.Waypoints)-1 && !f.sc.Loop {
			f.done = true
		} else {
			f.target = (f.target + 1) % len(f.sc.Waypoints)
			d, dist, speed = f.toTarget()
		}
	}
	if f.done {
		return vec{}
	}
	k := speed / dist
	vel := vec{d.n * k, d.e * k, d.u * k}
	f.pos.n += vel.n * dt
	f.pos.e += vel.e * dt
	f.pos.u += vel.u * dt
	return vel
}

// step advances the flight by one tick and returns what the drone reports.
func (f *flight) step() (telemetry.Frame, error) {
	f.tick++
	vel := f.move()

	// GPS noise goes on the reported position only. Adding it to f.pos would
	// turn it into a random walk and the drone would drift away. The three
	// draws are separate statements so their order is obvious and fixed.
	noiseN := f.rng.NormFloat64() * f.sc.NoiseM
	noiseE := f.rng.NormFloat64() * f.sc.NoiseM
	noiseU := f.rng.NormFloat64() * f.sc.NoiseM

	bootMs := uint32(f.tick * 1000 / f.tickHz)
	fix, sats := 3, 14
	if f.sc.NoFix.contains(bootMs) {
		fix, sats = 1, 3
	}
	wire, err := telemetry.ToWire(telemetry.Frame{
		TBootMs:    bootMs,
		Lat:        f.origin.Lat + (f.pos.n+noiseN)/metresPerDegree,
		Lon:        f.origin.Lon + (f.pos.e+noiseE)/(metresPerDegree*f.cosLat),
		RelAltM:    f.pos.u + noiseU,
		VNorth:     vel.n,
		VEast:      vel.e,
		VDown:      -vel.u, // climbing (positive up) is negative down
		HeadingDeg: headingFrom(vel.n, vel.e),
		Fix:        fix,
		Sats:       sats,
	}, homeAltM)
	if err != nil {
		return telemetry.Frame{}, fmt.Errorf("tick %d: %w", f.tick, err)
	}
	// Through the wire integers and back, so that simulated frames carry the same
	// rounding, units and signs as frames from a real autopilot.
	return telemetry.FromWire(wire)
}

// toTarget returns the vector to the current target, its length, and the speed to
// fly there.
func (f *flight) toTarget() (d vec, dist, speed float64) {
	w := f.sc.Waypoints[f.target]
	t := f.local(w)
	d = vec{t.n - f.pos.n, t.e - f.pos.e, t.u - f.pos.u}
	speed = f.sc.SpeedMps
	if w.SpeedMps > 0 {
		speed = w.SpeedMps
	}
	return d, math.Sqrt(d.n*d.n + d.e*d.e + d.u*d.u), speed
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
