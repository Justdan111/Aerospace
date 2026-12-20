package engine

import (
	"math"
	"slices"
	"testing"
	"testing/synctest"
	"time"

	"geofencemonitor/backend/internal/fence"
	"geofencemonitor/backend/internal/telemetry"
)

// settle makes the engine believe the vehicle is inside.
func settle(t *testing.T, rec *recorder, send func(telemetry.Frame)) {
	t.Helper()
	for range 3 {
		send(insideFrame())
	}
	if u := rec.Updates(); u[len(u)-1].State != fence.Inside {
		t.Fatalf("state %v after three good frames, want INSIDE", u[len(u)-1].State)
	}
}

func lastState(rec *recorder) fence.State {
	if a := rec.Alerts(); len(a) > 0 {
		return a[len(a)-1].To
	}
	return fence.Unknown
}

// Whatever is wrong with a frame, the answer is UNKNOWN, at once, and it stays
// UNKNOWN for as long as the frames stay bad.
func TestBadFramesAreNeverInside(t *testing.T) {
	nan, inf := math.NaN(), math.Inf(1)
	heading := func(deg float64) *float64 { return &deg }
	tests := map[string]func(*telemetry.Frame){
		"lat NaN":         func(f *telemetry.Frame) { f.Lat = nan },
		"lon NaN":         func(f *telemetry.Frame) { f.Lon = nan },
		"lat +Inf":        func(f *telemetry.Frame) { f.Lat = inf },
		"lon -Inf":        func(f *telemetry.Frame) { f.Lon = -inf },
		"lat 91":          func(f *telemetry.Frame) { f.Lat = 91 },
		"lon 181":         func(f *telemetry.Frame) { f.Lon = 181 },
		"0,0":             func(f *telemetry.Frame) { f.Lat, f.Lon = 0, 0 }, // a receiver's favourite wrong answer
		"altitude NaN":    func(f *telemetry.Frame) { f.RelAltM = nan },
		"altitude -10000": func(f *telemetry.Frame) { f.RelAltM = -10000 },
		"altitude 1e9":    func(f *telemetry.Frame) { f.RelAltM = 1e9 },
		"fix 0":           func(f *telemetry.Frame) { f.Fix = 0 },
		"fix -1":          func(f *telemetry.Frame) { f.Fix = -1 },
		"heading 400":     func(f *telemetry.Frame) { f.HeadingDeg = heading(400) },
		"heading NaN":     func(f *telemetry.Frame) { f.HeadingDeg = heading(nan) },
		"speed NaN":       func(f *telemetry.Frame) { f.VNorth = nan },
		"speed 500 m/s":   func(f *telemetry.Frame) { f.VEast = 500 },
	}
	for name, spoil := range tests {
		t.Run(name, func(t *testing.T) {
			inBubble(t, func(t *testing.T, rec *recorder, send func(telemetry.Frame)) {
				settle(t, rec, send)
				for i := range 10 {
					f := insideFrame()
					spoil(&f)
					send(f)
					got := lastState(rec)
					// A position that stays at 0,0 is believed after a while. Then it is far
					// outside the fence, which is BREACH.
					if believed := name == "0,0" && i >= 3 && got == fence.Breach; got != fence.Unknown && !believed {
						t.Fatalf("bad frame %d: state %v, want UNKNOWN", i+1, got)
					}
				}
				// And it can recover.
				for range 5 {
					send(insideFrame())
				}
				if got := lastState(rec); got != fence.Inside {
					t.Errorf("state %v after five good frames, want INSIDE", got)
				}
			})
		})
	}
}

// MAVLink packets can be repeated or overtake each other. An older position must not
// replace a newer one.
func TestOldAndRepeatedFramesAreDropped(t *testing.T) {
	inBubble(t, func(t *testing.T, rec *recorder, send func(telemetry.Frame)) {
		settle(t, rec, send)
		latest := insideFrame()
		send(latest)
		before := len(rec.Updates())

		older := latest
		older.TBootMs -= 100
		older.RelAltM = 119 // would be a WARNING if it counted
		send(older)
		repeated := latest
		repeated.RelAltM = 119
		send(repeated)
		if len(rec.Updates()) != before || lastState(rec) != fence.Inside {
			t.Errorf("old frames were used: %d updates, want %d; state %v", len(rec.Updates()), before, lastState(rec))
		}
	})
}

// A vehicle that reboots starts counting from zero, so all its frames look old. That
// may not silence it for ever, and while it lasts the state may not stay INSIDE.
func TestVehicleRebootIsUnknownAndThenRecovers(t *testing.T) {
	inBubble(t, func(t *testing.T, rec *recorder, send func(telemetry.Frame)) {
		settle(t, rec, send)
		f := insideFrame()
		f.TBootMs = 0
		for range 8 { // 1.6 s
			synctest.Sleep(200 * time.Millisecond)
			f.TBootMs += 200
			send(f)
		}
		if got := lastState(rec); got != fence.Unknown {
			t.Errorf("after 1.6 s of old frames: %v, want UNKNOWN: they must not feed the watchdog", got)
		}
		for range 3 {
			synctest.Sleep(200 * time.Millisecond)
			f.TBootMs += 200
			send(f)
		}
		if got := lastState(rec); got != fence.Inside {
			t.Errorf("state %v, want INSIDE once the new clock is accepted", got)
		}
	})
}

// A single wrong position far away: UNKNOWN, not a breach and not inside.
func TestImpossibleJumpIsUnknown(t *testing.T) {
	inBubble(t, func(t *testing.T, rec *recorder, send func(telemetry.Frame)) {
		settle(t, rec, send)
		glitch := insideFrame()
		glitch.Lat += 0.01 // 1.1 km in 0.2 s
		send(glitch)
		for range 4 {
			send(insideFrame())
		}
		want := []fence.Transition{{From: fence.Unknown, To: fence.Inside}, {From: fence.Inside, To: fence.Unknown}, {From: fence.Unknown, To: fence.Inside}}
		if got := transitions(rec.Alerts()); !slices.Equal(got, want) {
			t.Errorf("transitions %v, want %v", got, want)
		}
		if a := rec.Alerts()[1]; a.Lat == glitch.Lat {
			t.Error("the alert carries the impossible position as the last trusted one")
		}
	})
}

// If the vehicle really is at the new place, it has to be believed soon. Otherwise one
// long gap would leave the state UNKNOWN for as long as the vehicle hovers.
func TestJumpThatStaysIsBelievedAfterThreeMoreFrames(t *testing.T) {
	inBubble(t, func(t *testing.T, rec *recorder, send func(telemetry.Frame)) {
		settle(t, rec, send)
		for i := range 4 {
			if got := lastState(rec); i > 0 && got != fence.Unknown {
				t.Fatalf("after %d frames at the new place: %v, want UNKNOWN", i, got)
			}
			there := insideFrame()
			there.Lat += 0.01 // 1.1 km away, far outside the fence
			send(there)
		}
		if got := lastState(rec); got != fence.Breach {
			t.Errorf("after four frames at the new place: %v, want BREACH", got)
		}
	})
}

// The dangerous direction: a vehicle in BREACH may not become INSIDE by teleporting.
func TestJumpBackInsideDoesNotClearABreach(t *testing.T) {
	inBubble(t, func(t *testing.T, rec *recorder, send func(telemetry.Frame)) {
		for range 3 {
			send(outsideFrame())
		}
		back := insideFrame() // 250 m in 0.2 s
		send(back)
		if got := lastState(rec); got != fence.Unknown {
			t.Errorf("state %v right after the jump, want UNKNOWN", got)
		}
	})
}

func TestWhatCountsAsAJump(t *testing.T) {
	const metre = 1 / 111195.08 // in degrees of latitude
	tests := []struct {
		name          string
		north, up     float64 // movement in metres
		dtMs          uint32
		before, after float64 // reported speed
		jump          bool
	}{
		{"normal flight", 2, 0, 200, 10, 10, false},
		{"GPS noise while hovering", 9.9, 0, 200, 0, 0, false},
		{"just too far for a hover", 10.1, 0, 200, 0, 0, true},
		{"three times the speed plus noise", 15.9, 0, 200, 10, 10, false},
		{"just over that", 16.1, 0, 200, 10, 10, true},
		{"braking: the earlier speed counts", 15.9, 0, 200, 10, 0, false},
		{"after 4 s without frames", 100, 0, 4000, 10, 10, false},
		{"straight up", 0, 50, 200, 1, 1, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			a := telemetry.Frame{TBootMs: 1000, Lat: 9.077, Lon: 7.4, RelAltM: 50, VNorth: tt.before, Fix: 3}
			b := a
			b.TBootMs += tt.dtMs
			b.Lat += tt.north * metre
			b.RelAltM += tt.up
			b.VNorth = tt.after
			if got := jumped(a, b); got != tt.jump {
				t.Errorf("jumped = %v, want %v", got, tt.jump)
			}
		})
	}
}

func TestWatchdogAt1400And1600Milliseconds(t *testing.T) {
	for gap, want := range map[time.Duration]fence.State{
		1400 * time.Millisecond: fence.Inside,
		1600 * time.Millisecond: fence.Unknown,
	} {
		inBubble(t, func(t *testing.T, rec *recorder, send func(telemetry.Frame)) {
			settle(t, rec, send)
			synctest.Sleep(gap)
			if got := lastState(rec); got != want {
				t.Errorf("after %v: %v, want %v", gap, got, want)
			}
		})
	}
}

// The first frame of a new simulated flight (an operator switched the scenario) is far
// from the last frame of the old one. The source marks it, so it is not a data fault:
// no UNKNOWN, no alert (SPEC §5.3).
func TestNewTrackIsNotAJump(t *testing.T) {
	for _, marked := range []bool{true, false} {
		inBubble(t, func(t *testing.T, rec *recorder, send func(telemetry.Frame)) {
			settle(t, rec, send)
			before := len(rec.Alerts())
			moved := insideFrame()
			moved.Lat, moved.Lon = 9.076950, 7.399500 // 300 m west, still in the lower leg
			moved.NewTrack = marked
			send(moved)
			got := lastState(rec)
			if marked && (got != fence.Inside || len(rec.Alerts()) != before) {
				t.Errorf("marked new track: state %v and %d new alerts, want INSIDE and none", got, len(rec.Alerts())-before)
			}
			if !marked && got != fence.Unknown {
				t.Errorf("the same move without the mark: state %v, want UNKNOWN (it is a jump)", got)
			}
		})
	}
}

// The mark forgets the reference for that one frame. A jump right after it is still a jump,
// and a marked frame that is itself bad is still bad.
func TestNewTrackResetsOnlyOnce(t *testing.T) {
	inBubble(t, func(t *testing.T, rec *recorder, send func(telemetry.Frame)) {
		settle(t, rec, send)
		moved := insideFrame()
		moved.Lon = 7.399500
		moved.NewTrack = true
		send(moved)
		glitch := insideFrame() // back east, 300 m in 0.2 s, unmarked
		send(glitch)
		if got := lastState(rec); got != fence.Unknown {
			t.Errorf("jump after a new track: %v, want UNKNOWN", got)
		}
	})
	inBubble(t, func(t *testing.T, rec *recorder, send func(telemetry.Frame)) {
		settle(t, rec, send)
		bad := insideFrame()
		bad.Fix = 1
		bad.NewTrack = true
		send(bad)
		if got := lastState(rec); got != fence.Unknown {
			t.Errorf("marked frame without a fix: %v, want UNKNOWN", got)
		}
	})
}
