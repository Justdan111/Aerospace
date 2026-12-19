package fence

import (
	"math"

	"geofencemonitor/backend/internal/geo"
)

// State is what the monitor currently believes about the vehicle.
type State string

const (
	Unknown State = "UNKNOWN" // no trustworthy position; never treated as safe
	Inside  State = "INSIDE"
	Warning State = "WARNING"
	Breach  State = "BREACH"
)

// Transition is a change of state.
type Transition struct{ From, To State }

// Tracker is the state machine of SPEC §5. It is quick to alarm (one bad tick) and
// slow to clear (several good ticks, with room to spare), so a vehicle jittering on
// the boundary raises one alert and not a storm of them.
//
// A Tracker is not safe for concurrent use: one goroutine owns it.
type Tracker struct {
	warnM, hystM      float64
	clearTicks        int
	unknownClearTicks int

	state State
	good  int // consecutive good ticks towards leaving UNKNOWN or BREACH
}

// NewTracker returns a tracker in UNKNOWN, with the margins and tick counts of cfg.
func NewTracker(cfg Config) *Tracker {
	return &Tracker{
		warnM: cfg.WarnMarginM, hystM: cfg.HysteresisM,
		clearTicks: cfg.ClearTicks, unknownClearTicks: cfg.UnknownClearTicks,
		state: Unknown,
	}
}

// State returns the current state.
func (t *Tracker) State() State { return t.state }

// Step takes one tick and returns the new state, plus the transition if the state
// changed (nil if not). clearance is ignored when valid is false.
func (t *Tracker) Step(valid bool, clearance float64) (State, *Transition) {
	from := t.state
	next := t.next(valid, clearance)
	if next == from {
		return from, nil
	}
	t.state = next
	t.good = 0 // progress made in one state never counts in another
	return next, &Transition{From: from, To: next}
}

// next decides the next state. It updates only the good-tick counter.
func (t *Tracker) next(valid bool, c float64) State {
	// NaN fails every comparison, so without this check classify would call it
	// INSIDE.
	if !valid || math.IsNaN(c) {
		t.good = 0
		return Unknown
	}
	switch t.state {
	case Unknown:
		t.good++
		if t.good >= t.unknownClearTicks {
			return classify(c, t.warnM)
		}
	case Inside:
		return classify(c, t.warnM)
	case Warning:
		if c < -geo.Eps {
			return Breach
		}
		if c >= t.warnM+t.hystM {
			return Inside
		}
	case Breach:
		if c < t.hystM {
			t.good = 0
			return Breach
		}
		t.good++
		if t.good >= t.clearTicks {
			if c >= t.warnM+t.hystM {
				return Inside
			}
			return Warning
		}
	}
	return t.state
}

// classify judges a clearance on its own, without history.
func classify(c, warnM float64) State {
	switch {
	case c < -geo.Eps:
		return Breach
	case c <= warnM:
		return Warning
	default:
		return Inside
	}
}
