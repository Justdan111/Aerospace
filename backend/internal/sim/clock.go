package sim

import "time"

// Clock is the only way the simulator learns that time is passing. Nothing in
// this package may call time.Now or time.Sleep directly.
type Clock interface {
	// Tick returns a channel that delivers once every d, and a function that
	// stops it.
	Tick(d time.Duration) (ticks <-chan time.Time, stop func())
}

// SystemClock is the real clock. Inside a testing/synctest bubble the time
// package is faked, so SystemClock runs at full speed there with no changes.
type SystemClock struct{}

// Tick implements Clock.
func (SystemClock) Tick(d time.Duration) (<-chan time.Time, func()) {
	t := time.NewTicker(d)
	return t.C, t.Stop
}
