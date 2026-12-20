package engine

import (
	"context"
	"math"
	"slices"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"geofencemonitor/backend/internal/fence"
	"geofencemonitor/backend/internal/telemetry"
)

// recorder is a Sink that keeps everything, in order. The engine writes to it from
// its own goroutine while the test reads, hence the mutex.
type recorder struct {
	start time.Time

	mu      sync.Mutex
	updates []Update
	alerts  []Alert
	at      []time.Duration // when each alert arrived
	order   []string
}

func (r *recorder) Telemetry(u Update) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.updates = append(r.updates, u)
	r.order = append(r.order, "telemetry")
}

func (r *recorder) Alert(a Alert) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.alerts = append(r.alerts, a)
	r.at = append(r.at, time.Since(r.start))
	r.order = append(r.order, "alert")
}

func (r *recorder) Updates() []Update {
	r.mu.Lock()
	defer r.mu.Unlock()
	return slices.Clone(r.updates)
}
func (r *recorder) Alerts() []Alert     { r.mu.Lock(); defer r.mu.Unlock(); return slices.Clone(r.alerts) }
func (r *recorder) At() []time.Duration { r.mu.Lock(); defer r.mu.Unlock(); return slices.Clone(r.at) }
func (r *recorder) Order() []string     { r.mu.Lock(); defer r.mu.Unlock(); return slices.Clone(r.order) }

// inBubble runs f against a running engine on a fake clock.
func inBubble(t *testing.T, f func(t *testing.T, rec *recorder, send func(telemetry.Frame))) {
	t.Helper()
	fc, err := fence.Demo()
	if err != nil {
		t.Fatal(err)
	}
	synctest.Test(t, func(t *testing.T) {
		rec := &recorder{start: time.Now()}
		frames := make(chan telemetry.Frame)
		go New(fc, rec, nil).Run(t.Context(), frames)
		f(t, rec, func(fr telemetry.Frame) {
			frames <- fr
			synctest.Wait()
		})
	})
}

var bootMs uint32

func insideFrame() telemetry.Frame { // SPEC §3.5 "deep inside lower leg"
	bootMs += 200
	return telemetry.Frame{TBootMs: bootMs, Lat: 9.076950, Lon: 7.402243, RelAltM: 50, VEast: 10, Fix: 3, Sats: 14}
}

const outsideStepMs = 20_000

func outsideFrame() telemetry.Frame { // SPEC §3.5 "55 m outside east edge"
	bootMs += outsideStepMs - 200 // time to fly the 250 m from an inside frame
	f := insideFrame()
	f.Lat, f.Lon = 9.077399, 7.404565
	return f
}

func transitions(alerts []Alert) []fence.Transition {
	var out []fence.Transition
	for _, a := range alerts {
		out = append(out, fence.Transition{From: a.From, To: a.To})
	}
	return out
}

func TestOneAlertPerTransitionNotPerTick(t *testing.T) {
	inBubble(t, func(t *testing.T, rec *recorder, send func(telemetry.Frame)) {
		for range 10 {
			send(insideFrame())
		}
		var last telemetry.Frame
		for range 10 {
			last = outsideFrame()
			send(last)
		}
		want := []fence.Transition{{From: fence.Unknown, To: fence.Inside}, {From: fence.Inside, To: fence.Breach}}
		if got := transitions(rec.Alerts()); !slices.Equal(got, want) {
			t.Fatalf("transitions = %v, want %v", got, want)
		}
		a := rec.Alerts()[1]
		if a.Seq != 2 || a.ClearanceM == nil || math.Abs(*a.ClearanceM+55.01) > 0.2 ||
			!slices.Equal(a.Reasons, []fence.Reason{fence.OutsideInclusion}) ||
			a.Lat != last.Lat || a.Lon != last.Lon || a.RelAltM != 50 || a.TBootMs != last.TBootMs-9*outsideStepMs {
			t.Errorf("breach alert = %+v", a)
		}
		if len(rec.Updates()) != 20 || rec.Updates()[19].Seq != 20 || rec.Updates()[19].State != fence.Breach {
			t.Errorf("%d updates, last %+v", len(rec.Updates()), rec.Updates()[len(rec.Updates())-1])
		}
		// Frame 11 broke the fence, and At is that moment. No fake time has passed.
		if !a.At.Equal(rec.start) {
			t.Errorf("At = %v, want %v", a.At, rec.start)
		}
		// The alert for a tick goes out before the telemetry of that tick.
		if !slices.Equal(rec.Order()[:4], []string{"telemetry", "telemetry", "alert", "telemetry"}) {
			t.Errorf("order = %v", rec.Order()[:4])
		}
	})
}

// SPEC §6: clearance is null whenever the state is UNKNOWN.
func TestNoClearanceWhileUnknown(t *testing.T) {
	inBubble(t, func(t *testing.T, rec *recorder, send func(telemetry.Frame)) {
		for _, fix := range []int{3, 3, 3, 2, 3} {
			f := outsideFrame()
			f.Fix = fix
			send(f)
		}
		for i, u := range rec.Updates() {
			if unknown := u.State == fence.Unknown; (u.ClearanceM == nil) != unknown || (unknown && len(u.Reasons) != 0) || u.Reasons == nil {
				t.Errorf("update %d: state %v clearance %v reasons %v", i, u.State, u.ClearanceM, u.Reasons)
			}
		}
		if last := rec.Alerts()[len(rec.Alerts())-1]; last.To != fence.Unknown || last.ClearanceM != nil || last.Reasons == nil {
			t.Errorf("last alert = %+v, want UNKNOWN with no clearance", last)
		}
	})
}

// Losing the fix is UNKNOWN even when the position fields still look fine, and
// the alert says where the vehicle was last known to be.
func TestUntrustedFrameIsUnknownAndKeepsTheLastGoodPosition(t *testing.T) {
	inBubble(t, func(t *testing.T, rec *recorder, send func(telemetry.Frame)) {
		var good telemetry.Frame
		for range 3 {
			good = insideFrame()
			send(good)
		}
		bad := insideFrame()
		bad.Fix, bad.Lat, bad.Lon = 1, math.NaN(), 0
		send(bad)
		a := rec.Alerts()[len(rec.Alerts())-1]
		if a.From != fence.Inside || a.To != fence.Unknown {
			t.Fatalf("alert = %+v, want INSIDE → UNKNOWN", a)
		}
		if a.Lat != good.Lat || a.Lon != good.Lon || a.TBootMs != bad.TBootMs {
			t.Errorf("alert position %v,%v at %d ms, want the last good position at %d ms", a.Lat, a.Lon, a.TBootMs, bad.TBootMs)
		}
		if len(rec.Updates()) != 4 {
			t.Errorf("%d updates, want 4: untrusted frames are still forwarded", len(rec.Updates()))
		}
	})
}

func TestWatchdogFiresOnceAfterOneAndAHalfSeconds(t *testing.T) {
	inBubble(t, func(t *testing.T, rec *recorder, send func(telemetry.Frame)) {
		for range 3 {
			send(insideFrame())
		}
		synctest.Sleep(1499 * time.Millisecond)
		if len(rec.Alerts()) != 1 {
			t.Fatalf("after 1.499 s: alerts %v, want only the first", transitions(rec.Alerts()))
		}
		synctest.Sleep(time.Millisecond)
		if len(rec.Alerts()) != 2 || rec.Alerts()[1].To != fence.Unknown {
			t.Fatalf("after 1.5 s: alerts %v, want INSIDE → UNKNOWN", transitions(rec.Alerts()))
		}
		if got := rec.Alerts()[1].At.Sub(rec.start); got != StaleAfter {
			t.Errorf("At is %v after the last frame, want %v", got, StaleAfter)
		}
		synctest.Sleep(time.Minute)
		if len(rec.Alerts()) != 2 {
			t.Errorf("a long silence gave %d alerts, want 2", len(rec.Alerts()))
		}
		// Recovery needs three good frames, like any other way out of UNKNOWN.
		send(insideFrame())
		send(insideFrame())
		if len(rec.Alerts()) != 2 {
			t.Error("recovered after two frames, want three")
		}
		send(insideFrame())
		if len(rec.Alerts()) != 3 || rec.Alerts()[2].To != fence.Inside {
			t.Errorf("alerts = %v, want a recovery to INSIDE", transitions(rec.Alerts()))
		}
	})
}

// Frames that arrive but cannot be trusted must not look like a dead link, and a
// slow but steady stream must never trip the watchdog.
func TestWatchdogIsResetByEveryFrame(t *testing.T) {
	inBubble(t, func(t *testing.T, rec *recorder, send func(telemetry.Frame)) {
		for range 20 {
			send(insideFrame())
			synctest.Sleep(1400 * time.Millisecond)
		}
		if len(rec.Alerts()) != 1 {
			t.Errorf("alerts = %v, want only UNKNOWN → INSIDE", transitions(rec.Alerts()))
		}
	})
}

func TestRunStopsOnCancel(t *testing.T) {
	fc, err := fence.Demo()
	if err != nil {
		t.Fatal(err)
	}
	synctest.Test(t, func(t *testing.T) {
		ctx, cancel := context.WithCancel(t.Context())
		done := make(chan struct{})
		go func() { defer close(done); New(fc, &recorder{}, nil).Run(ctx, make(chan telemetry.Frame)) }()
		cancel()
		<-done // a deadlock here fails the test
	})
}
