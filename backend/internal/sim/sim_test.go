package sim

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"math"
	"testing"
	"testing/synctest"
	"time"

	"geofencemonitor/backend/internal/telemetry"
)

const (
	testHz     = 5
	testPeriod = 200 * time.Millisecond
)

func newSource(t *testing.T, cfg Config) *SimSource {
	t.Helper()
	s, err := New(cfg)
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func patrolConfig(seed uint64) Config {
	return Config{Scenario: "patrol", Seed: seed, TickHz: testHz, Clock: SystemClock{}}
}

// collect runs src until it has produced n frames, then cancels it and waits
// for it to stop.
func collect(t *testing.T, src telemetry.Source, n int) []telemetry.Frame {
	t.Helper()
	ctx, cancel := context.WithCancel(t.Context())
	out := make(chan telemetry.Frame)
	stopped := make(chan error, 1)
	go func() { stopped <- src.Run(ctx, out) }()

	frames := make([]telemetry.Frame, 0, n)
	for len(frames) < n {
		select {
		case f := <-out:
			frames = append(frames, f)
		case err := <-stopped:
			t.Fatalf("source stopped after %d of %d frames: %v", len(frames), n, err)
		}
	}
	cancel()
	if err := <-stopped; !errors.Is(err, context.Canceled) {
		t.Fatalf("Run returned %v, want context.Canceled", err)
	}
	return frames
}

// patrolFrames runs the patrol in its own fake-clock bubble, starting
// startDelay after the bubble's epoch.
func patrolFrames(t *testing.T, seed uint64, n int, startDelay time.Duration) []telemetry.Frame {
	t.Helper()
	var frames []telemetry.Frame
	synctest.Test(t, func(t *testing.T) {
		synctest.Sleep(startDelay)
		frames = collect(t, newSource(t, patrolConfig(seed)), n)
	})
	return frames
}

func encode(t *testing.T, frames []telemetry.Frame) []byte {
	t.Helper()
	b, err := json.Marshal(frames)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

// Every synctest bubble starts at the same fake instant, so two plain runs
// would agree even if the simulator read time.Now(). Starting the second run
// at an odd offset is what makes this test able to catch that.
func TestSameSeedGivesIdenticalFrames(t *testing.T) {
	a := encode(t, patrolFrames(t, 42, 300, 0))
	b := encode(t, patrolFrames(t, 42, 300, 37*time.Hour+123*time.Millisecond))
	if !bytes.Equal(a, b) {
		t.Error("two runs with seed 42 differ")
	}
}

func TestDifferentSeedGivesDifferentFrames(t *testing.T) {
	a := encode(t, patrolFrames(t, 42, 300, 0))
	b := encode(t, patrolFrames(t, 43, 300, 0))
	if bytes.Equal(a, b) {
		t.Error("seeds 42 and 43 gave identical frames: the seed is not used")
	}
}

// One source, Run twice: the second run must not continue from the first.
func TestRunStartsFromTheBeginningEachTime(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		src := newSource(t, patrolConfig(42))
		a, b := encode(t, collect(t, src, 50)), encode(t, collect(t, src, 50))
		if !bytes.Equal(a, b) {
			t.Error("second Run of the same source differs from the first")
		}
	})
}

// manualClock ticks only when the test says so.
type manualClock struct {
	ticks   chan time.Time
	period  time.Duration
	stopped bool
}

func (c *manualClock) Tick(d time.Duration) (<-chan time.Time, func()) {
	c.period = d
	return c.ticks, func() { c.stopped = true }
}

// Proves the simulator is driven by the injected clock and nothing else: this
// clock hands out a nonsense time and the frames must be the same as ever.
func TestFramesDependOnlyOnTickCount(t *testing.T) {
	clock := &manualClock{ticks: make(chan time.Time)}
	cfg := patrolConfig(42)
	cfg.Clock = clock
	src := newSource(t, cfg)

	ctx, cancel := context.WithCancel(t.Context())
	out := make(chan telemetry.Frame)
	stopped := make(chan error, 1)
	go func() { stopped <- src.Run(ctx, out) }()
	var got []telemetry.Frame
	for range 20 {
		clock.ticks <- time.Unix(0, 0)
		got = append(got, <-out)
	}
	cancel()
	<-stopped

	if want := patrolFrames(t, 42, 20, 0); !bytes.Equal(encode(t, got), encode(t, want)) {
		t.Error("frames depend on something other than the tick count")
	}
	if clock.period != testPeriod {
		t.Errorf("asked the clock for a %v period, want %v", clock.period, testPeriod)
	}
	if !clock.stopped {
		t.Error("Run did not stop its ticker")
	}
}

func TestSixtySecondsAtFiveHertz(t *testing.T) {
	realStart := time.Now()
	synctest.Test(t, func(t *testing.T) {
		start := time.Now()
		frames := collect(t, newSource(t, patrolConfig(42)), 300)
		if got := time.Since(start); got != 60*time.Second {
			t.Errorf("300 frames took %v of simulated time, want exactly 60s", got)
		}
		for i, f := range frames {
			if want := uint32(i+1) * 200; f.TBootMs != want {
				t.Fatalf("frame %d: TBootMs = %d, want %d", i, f.TBootMs, want)
			}
		}
	})
	t.Logf("60 simulated seconds took %v of real time", time.Since(realStart))
}

func TestRunStopsWhenNobodyIsReceiving(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx, cancel := context.WithCancel(t.Context())
		stopped := make(chan error, 1)
		go func() { stopped <- newSource(t, patrolConfig(42)).Run(ctx, make(chan telemetry.Frame)) }()
		synctest.Sleep(time.Second) // Run is now stuck sending its first frame
		cancel()
		synctest.Wait()
		select {
		case err := <-stopped:
			if !errors.Is(err, context.Canceled) {
				t.Errorf("Run returned %v, want context.Canceled", err)
			}
		default:
			t.Error("Run ignored cancellation while blocked on a send")
		}
	})
}

// --- the flight itself ---

func TestPatrolFramesAreTrustedAndFlyAtTenMetresPerSecond(t *testing.T) {
	for i, f := range patrolFrames(t, 42, 600, 0) {
		if err := f.Validate(); err != nil {
			t.Fatalf("frame %d: %v", i, err)
		}
		speed := math.Sqrt(f.VNorth*f.VNorth + f.VEast*f.VEast + f.VDown*f.VDown)
		if math.Abs(speed-10) > 0.02 { // 0.02: velocity is rounded to whole cm/s
			t.Fatalf("frame %d: speed %v m/s, want 10", i, speed)
		}
		if f.HeadingDeg == nil {
			t.Fatalf("frame %d: moving but heading unknown", i)
		}
		wantHdg := math.Mod(math.Atan2(f.VEast, f.VNorth)*180/math.Pi+360, 360)
		diff := math.Abs(math.Mod(*f.HeadingDeg-wantHdg+540, 360) - 180)
		if diff > 0.1 {
			t.Fatalf("frame %d: heading %v°, velocity points to %v°", i, *f.HeadingDeg, wantHdg)
		}
	}
}

// noiselessPatrol is the true path of the patrol, without simulated GPS error. The
// source must be created inside the bubble: it owns a channel, and fake time
// stands still while a goroutine waits on a channel from outside.
func noiselessPatrol(t *testing.T, n int) (frames []telemetry.Frame) {
	t.Helper()
	synctest.Test(t, func(t *testing.T) {
		src := newSource(t, patrolConfig(42))
		src.scenario.NoiseM = 0
		frames = collect(t, src, n)
	})
	return frames
}

// With noise off, each position must be the previous one plus velocity × dt.
// Altitude goes UP when VDown is NEGATIVE.
func TestPositionIntegratesVelocity(t *testing.T) {
	frames := noiselessPatrol(t, 600)

	const dt = 0.2
	const tol = 0.02 // degE7 rounding (~1 cm each end) plus cm/s rounding × dt
	climbs, descents := 0, 0
	for i := 1; i < len(frames); i++ {
		a, b := frames[i-1], frames[i]
		north := (b.Lat - a.Lat) * testMetresPerDegree
		east := (b.Lon - a.Lon) * testMetresPerDegree * math.Cos(a.Lat*math.Pi/180)
		up := b.RelAltM - a.RelAltM
		if math.Abs(north-b.VNorth*dt) > tol || math.Abs(east-b.VEast*dt) > tol || math.Abs(up+b.VDown*dt) > tol {
			t.Fatalf("frame %d moved (n %.3f, e %.3f, up %.3f) m but velocity × dt is (n %.3f, e %.3f, down %.3f)",
				i, north, east, up, b.VNorth*dt, b.VEast*dt, b.VDown*dt)
		}
		if up > 0.02 {
			climbs++
			if b.VDown >= 0 {
				t.Fatalf("frame %d climbs %.3f m but VDown = %v, want negative", i, up, b.VDown)
			}
		}
		if up < -0.02 {
			descents++
		}
	}
	if climbs == 0 || descents == 0 {
		t.Errorf("patrol has %d climbing and %d descending ticks; it needs both to exercise the vz sign", climbs, descents)
	}
}

func TestReportedNoiseIsAboutThirtyCentimetres(t *testing.T) {
	noisy := patrolFrames(t, 42, 3000, 0)
	truth := noiselessPatrol(t, 3000)

	var sumSq float64
	for i := range noisy {
		d := (noisy[i].Lat - truth[i].Lat) * testMetresPerDegree
		sumSq += d * d
	}
	sigma := math.Sqrt(sumSq / float64(len(noisy)))
	if sigma < 0.27 || sigma > 0.33 {
		t.Errorf("northward noise σ = %.3f m, want about 0.3", sigma)
	}
	t.Logf("northward noise σ = %.3f m over %d frames", sigma, len(noisy))
}

// SPEC §10: the patrol stays at least 60 m from every fence edge. The distance
// helper lives in this test only; the geofence engine is Phase 2.
func TestPatrolStaysSixtyMetresFromEveryEdge(t *testing.T) {
	// SPEC §3.5
	inclusion := [][2]float64{
		{9.076500, 7.398600}, {9.076500, 7.404064}, {9.078748, 7.404064},
		{9.078748, 7.401332}, {9.080547, 7.401332}, {9.080547, 7.398600},
	}
	exclusion := [][2]float64{
		{9.077399, 7.399511}, {9.077399, 7.400421}, {9.078299, 7.400421}, {9.078299, 7.399511},
	}
	closest := math.Inf(1)
	for _, f := range patrolFrames(t, 42, 3000, 0) { // 10 minutes, several laps
		for _, poly := range [][][2]float64{inclusion, exclusion} {
			for i := range poly {
				closest = min(closest, distanceToEdge(f, poly[i], poly[(i+1)%len(poly)]))
			}
		}
	}
	if closest < 60 {
		t.Errorf("patrol came within %.1f m of a fence edge, want at least 60", closest)
	}
	t.Logf("closest approach to any edge: %.1f m", closest)
}

// distanceToEdge is the distance in metres from f to the segment a-b, on a
// flat plane centred on f.
func distanceToEdge(f telemetry.Frame, a, b [2]float64) float64 {
	local := func(p [2]float64) (x, y float64) {
		return (p[1] - f.Lon) * testMetresPerDegree * math.Cos(f.Lat*math.Pi/180), (p[0] - f.Lat) * testMetresPerDegree
	}
	ax, ay := local(a)
	bx, by := local(b)
	dx, dy := bx-ax, by-ay
	u := max(0, min(1, -(ax*dx+ay*dy)/(dx*dx+dy*dy)))
	return math.Hypot(ax+u*dx, ay+u*dy)
}

// 6371008.8 m × π/180, the SPEC §2 earth radius. Written out so the test does
// not share a constant with the code it checks.
const testMetresPerDegree = 111195.0797

func TestPatrolIsAClosedLoop(t *testing.T) {
	frames := patrolFrames(t, 42, 3000, 0)
	start, left, laps := frames[0], false, 0
	for _, f := range frames {
		d := math.Hypot((f.Lat-start.Lat)*testMetresPerDegree, (f.Lon-start.Lon)*testMetresPerDegree)
		if d > 50 {
			left = true
		}
		if left && d < 5 {
			laps++
			left = false
		}
	}
	if laps < 5 {
		t.Errorf("returned to the start %d times in 10 minutes, want at least 5", laps)
	}
}

func TestHeadingIsUnknownWhenNotMoving(t *testing.T) {
	if h := headingFrom(0, 0); h != nil {
		t.Errorf("headingFrom(0, 0) = %v, want nil", *h)
	}
	for _, tt := range []struct{ north, east, want float64 }{
		{10, 0, 0}, {0, 10, 90}, {-10, 0, 180}, {0, -10, 270},
	} {
		h := headingFrom(tt.north, tt.east)
		if h == nil || math.Abs(*h-tt.want) > 1e-9 {
			t.Errorf("headingFrom(%v, %v) = %v, want %v", tt.north, tt.east, h, tt.want)
		}
	}
}

func TestEveryScenarioIsDeterministic(t *testing.T) {
	for _, name := range Scenarios() {
		t.Run(name, func(t *testing.T) {
			run := func(delay time.Duration) (out []byte) {
				synctest.Test(t, func(t *testing.T) {
					synctest.Sleep(delay)
					cfg := patrolConfig(7)
					cfg.Scenario = name
					out = encode(t, collect(t, newSource(t, cfg), 200))
				})
				return out
			}
			if !bytes.Equal(run(0), run(time.Hour+time.Millisecond)) {
				t.Error("two runs with the same seed differ")
			}
		})
	}
}

func TestFlightHoldsStillAfterItsLastWaypoint(t *testing.T) {
	var frames []telemetry.Frame
	synctest.Test(t, func(t *testing.T) {
		cfg := patrolConfig(1)
		cfg.Scenario = "east_breach"
		frames = collect(t, newSource(t, cfg), 200)
	})
	a, b := frames[198], frames[199]
	if a.Lat != b.Lat || a.Lon != b.Lon {
		t.Error("still moving after the last waypoint")
	}
	if b.VEast != 0 || b.HeadingDeg != nil {
		t.Errorf("hovering with velocity %v and heading %v, want 0 and unknown", b.VEast, b.HeadingDeg)
	}
}

func TestSwitchScenario(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		src := newSource(t, patrolConfig(42))
		out := make(chan telemetry.Frame)
		go src.Run(t.Context(), out)
		for range 10 {
			<-out
		}
		if err := src.Switch(t.Context(), "nope", 1); !errors.Is(err, ErrUnknownScenario) {
			t.Errorf("unknown scenario: err = %v, want ErrUnknownScenario", err)
		}
		if err := src.Switch(t.Context(), "east_breach", 7); err != nil {
			t.Fatal(err)
		}
		var got []telemetry.Frame
		for range 20 {
			got = append(got, <-out)
		}
		cfg := patrolConfig(7)
		cfg.Scenario = "east_breach"
		// The same flight, except that the drone stays switched on: its clock goes on
		// from the 10 frames before.
		for i := range got {
			got[i].TBootMs -= 10 * 200
		}
		// The first frame of the new flight says so, and only that one (SPEC §5.3).
		for i, f := range got {
			if f.NewTrack != (i == 0) {
				t.Errorf("frame %d after the switch: NewTrack = %v", i, f.NewTrack)
			}
		}
		got[0].NewTrack = false
		if want := collect(t, newSource(t, cfg), 20); !bytes.Equal(encode(t, got), encode(t, want)) {
			t.Error("after Switch the frames are not those of a fresh east_breach flight")
		}
	})
}

func TestSwitchGivesUpWhenNothingIsRunning(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx, cancel := context.WithTimeout(t.Context(), time.Second)
		defer cancel()
		if err := newSource(t, patrolConfig(1)).Switch(ctx, "patrol", 1); !errors.Is(err, context.DeadlineExceeded) {
			t.Errorf("err = %v, want DeadlineExceeded", err)
		}
	})
}

func TestNewRejectsBadConfig(t *testing.T) {
	tests := []struct {
		name   string
		change func(*Config)
	}{
		{"unknown scenario", func(c *Config) { c.Scenario = "nope" }},
		{"zero rate", func(c *Config) { c.TickHz = 0 }},
		{"negative rate", func(c *Config) { c.TickHz = -5 }},
		{"absurd rate", func(c *Config) { c.TickHz = 51 }},
		{"no clock", func(c *Config) { c.Clock = nil }},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			cfg := patrolConfig(1)
			tt.change(&cfg)
			if _, err := New(cfg); err == nil {
				t.Error("New accepted it")
			}
		})
	}
}
