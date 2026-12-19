package telemetry

import "context"

// Source produces telemetry frames: the simulator today, a real MAVLink link
// later.
//
// The consumer (the geofence engine, from Phase 2) only ever holds a Source, so
// it can never find out which implementation it has. That is on purpose. If the
// engine could ask "are you the simulator?", its behaviour could differ between
// the tests and a real link, and passing tests would prove nothing about the
// real thing.
//
// Run blocks, sending frames on out until ctx is cancelled or the source fails,
// and always returns a non-nil error saying why it stopped (ctx.Err() after a
// cancellation). It never closes out: the caller made the channel and owns it.
type Source interface {
	Run(ctx context.Context, out chan<- Frame) error
}
