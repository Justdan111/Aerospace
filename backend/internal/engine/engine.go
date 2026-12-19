// Package engine joins the pieces: every frame is validated, measured against the
// fence and fed to the state machine, and the outcome goes to a Sink (SPEC §4, §5).
package engine

import (
	"context"
	"time"

	"geofencemonitor/backend/internal/fence"
	"geofencemonitor/backend/internal/telemetry"
)

// StaleAfter is how long the engine waits for a frame before it stops believing
// the last one (SPEC §4).
const StaleAfter = 1500 * time.Millisecond

// Update is one frame with the engine's verdict on it.
type Update struct {
	Seq   uint64
	Frame telemetry.Frame
	Verdict
}

// Alert reports one change of state.
type Alert struct {
	Seq      uint64 // 1, 2, 3, … for the life of the process
	From, To fence.State
	Verdict

	// The last trusted position. For a change to UNKNOWN this is where the
	// vehicle was last known to be.
	Lat, Lon, RelAltM float64
	TBootMs           uint32 // of the last frame received

	At time.Time // when the state changed, on the server's clock
}

// Verdict is the engine's opinion at one moment.
type Verdict struct {
	State      fence.State
	Reasons    []fence.Reason // never nil
	ClearanceM *float64       // nil while the state is UNKNOWN; 0 would mean "on the boundary"
}

// Sink receives the engine's output. Both methods are called from the engine's
// goroutine only, so they must return quickly.
type Sink interface {
	Telemetry(Update)
	Alert(Alert)
}

// Engine turns frames into verdicts. All its state belongs to the goroutine that
// runs Run, so there is no mutex.
type Engine struct {
	fence   *fence.Fence
	tracker *fence.Tracker
	sink    Sink

	updates, alerts uint64          // sequence numbers used so far
	lastGood        telemetry.Frame // the last frame with a trusted position
	lastBootMs      uint32          // of the last frame of any kind
}

// New returns an engine in state UNKNOWN.
func New(f *fence.Fence, sink Sink) *Engine {
	return &Engine{fence: f, tracker: fence.NewTracker(f.Config()), sink: sink}
}

// Run processes frames until ctx is cancelled.
func (e *Engine) Run(ctx context.Context, frames <-chan telemetry.Frame) {
	// The watchdog. Every frame pushes it back, so it only fires after a silence.
	stale := time.NewTimer(StaleAfter)
	defer stale.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case f := <-frames:
			stale.Reset(StaleAfter)
			e.process(f)
		case <-stale.C:
			// Not re-armed until the next frame: one silence is one event.
			e.step(false, fence.Result{})
		}
	}
}

func (e *Engine) process(f telemetry.Frame) {
	e.lastBootMs = f.TBootMs
	trusted := f.Validate() == nil
	var result fence.Result
	if trusted {
		e.lastGood = f
		result = e.fence.Eval(f.Lat, f.Lon, f.RelAltM)
	}
	verdict := e.step(trusted, result)
	e.updates++
	e.sink.Telemetry(Update{Seq: e.updates, Frame: f, Verdict: verdict})
}

// step advances the state machine, and sends an alert if the state changed.
func (e *Engine) step(trusted bool, r fence.Result) Verdict {
	state, change := e.tracker.Step(trusted, r.ClearanceM)
	v := Verdict{State: state, Reasons: []fence.Reason{}}
	if state != fence.Unknown {
		v.Reasons = r.Reasons
		v.ClearanceM = &r.ClearanceM
	}
	if change != nil {
		e.alerts++
		e.sink.Alert(Alert{
			Seq: e.alerts, From: change.From, To: change.To, Verdict: v,
			Lat: e.lastGood.Lat, Lon: e.lastGood.Lon, RelAltM: e.lastGood.RelAltM,
			TBootMs: e.lastBootMs, At: time.Now(),
		})
	}
	return v
}
