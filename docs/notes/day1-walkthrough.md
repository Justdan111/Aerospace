# Day 1 code walkthrough

Read it next to the code, in this order. Only the non-obvious lines are covered.

## `internal/telemetry/frame.go`
- `type WireFrame struct` / `type Frame struct`: two types for one sample, so the compiler stops you
  from passing centimetres where metres are expected.
- `HeadingDeg *float64`: a pointer can be `nil`, which gives a third answer besides "0" and "a
  number": "unknown". A plain `float64` would start at 0, which means due north.
- `var ErrNoFix = errors.New(...)`: a *sentinel error*, a fixed value callers can compare with.
- `fmt.Errorf("%w: ...", ErrNoFix, ...)`: `%w` *wraps* the sentinel, adding detail while
  `errors.Is(err, ErrNoFix)` stays true. That is how tests check the kind of error and not its text.
- `if !(f.Lat >= -90 && f.Lat <= 90)`: looks clumsy on purpose. Every comparison with NaN is false,
  so `f.Lat < -90 || f.Lat > 90` would let NaN through.
- `func (f Frame) Validate() error`: a method with a *value receiver*; it gets a copy and cannot
  change the caller's frame.

## `internal/telemetry/convert.go`
- `float64(w.LatE7) / 1e7`: Go never converts number types by itself, so each conversion is visible.
- `heading := ...; f.HeadingDeg = &heading`: `&` takes the address. Returning a pointer to a local
  variable is safe in Go; the compiler keeps it alive.
- `% 36000`: 359.996° rounds to 36000, which is not a legal wire value, so it wraps to 0.
- `for _, c := range []struct{...}{...}`: a small table of fields, so that the range check is
  written once. `dst *int32` is a pointer to the field to fill in.
- `roundTo`: converting NaN or a too-large float to an integer does not fail in Go, it gives
  garbage. The check has to come first.

## `internal/telemetry/source.go`
- `type Source interface { Run(...) error }`: any type with this method *is* a `Source`. There is no
  `implements` keyword.
- `out chan<- Frame`: a *send-only* channel. The compiler rejects a source that reads from it.
- `ctx context.Context`: the standard way to say "stop now". `ctx.Done()` is a channel that closes on
  cancellation.

## `internal/sim/clock.go`
- `Tick` returns two values: the channel and a function to stop it. Functions are ordinary values.
- `SystemClock struct{}`: a type with no data, there only to carry the method.

## `internal/sim/sim.go`
- `var _ telemetry.Source = (*SimSource)(nil)`: creates nothing. It makes the build fail if
  `SimSource` stops satisfying the interface.
- `defer stop()`: runs when `Run` returns, whichever `return` is taken.
- The first `select` waits for *either* a tick or cancellation. The second waits for *either* a
  receiver or cancellation. Without the second, `Run` would hang for ever if nobody was receiving.
- `case <-ticks:` throws the time away. That line is why frames cannot depend on the clock.
- `rand.New(rand.NewPCG(seed, seed))`: a private random generator. The package-level functions are
  randomly seeded, so they would give a different flight on every run.
- `newFlight` is called inside `Run`, so each run starts again from tick 0.
- `VDown: -vel.u`: the only place where "up" becomes "down".
- Noise is added to the *reported* position, never to `f.pos`. Otherwise the errors add up and the
  drone wanders off.

## `internal/hub/hub.go`
- `go h.Run(ctx)` (in `main.go`) starts a *goroutine*, a cheap thread managed by Go.
- `clients := make(map[*Client]struct{})`: a set. It is a local variable of `Run`, so no other
  goroutine can reach it, and no mutex is needed. Others ask through channels.
- `make(chan []byte, 1)`: a channel with room for one message, which is the latest-wins slot.
- `replace`: `select` with a `default` never waits. It empties the slot if there is something in it;
  then the send cannot block, because this goroutine is the only sender.
- `result: make(chan error, 1)`: room for one reply, so the hub can answer and move on even if the
  caller has gone.
- `case <-h.stopped:`: receiving from a *closed* channel succeeds at once, for everybody. That makes
  closing a channel the natural broadcast for "it is over".
- `atomic.Int64`: one number read by `/healthz` while `Run` writes it. Without it, this is a data race.

## `internal/api/messages.go`
- `` `json:"lat"` ``: a *struct tag*, text attached to a field that `encoding/json` reads to choose
  the JSON name.
- `Reasons: []string{}`: an empty slice encodes as `[]`; a nil slice would encode as `null`.
- `json.RawMessage`: "leave these bytes alone". It is used to echo `client_time`, and a nil one
  encodes as `null`, which gives `"fence": null`.

## `internal/api/server.go`
- `"GET /healthz"`: the method is part of the route, so a POST gets a 405 with no extra code.
- `s.publish(s.cfg.Hub.BroadcastTelemetry, ...)`: passes a method as a value. The message is
  marshalled here once, and every client gets the same bytes.
- `sync.Once`: closing a channel twice panics, so `BeginShutdown` makes sure it happens once.
- `sync.WaitGroup`: a counter of running handlers. `Wait()` blocks until it is back at 0.
- `Wait` wraps that in a goroutine because a `WaitGroup` cannot be used in a `select` directly.

## `internal/api/ws.go`
- One goroutine writes and one reads. The library allows concurrent writes, but a single writer makes
  the order obvious: `hello` is always first.
- The hub place is taken *before* `websocket.Accept`, because after the upgrade there is no HTTP
  response left to carry a 503.
- `context.Background()` and not `r.Context()`: cancelling a `Read` kills the socket at once. If
  shutdown cancelled it, the client would never see 1001.
- `readLoop` ignores most messages but must keep reading, because the library only handles close and
  ping frames during a `Read`.
- `select { case pongs <- pong: case <-ctx.Done(): }`: the way out if the writer has already given up.
  The first version of the tests did not cover this; a planted bug showed the gap.

## `cmd/server/config.go`
- `getenv func(string) string`: tests pass in a map lookup, so they need no real environment.
- A bad value stops the start-up. A server that quietly ignores `MAX_CLIENTS=5O` is worse.

## `cmd/server/main.go`
- `main` only calls `start`, because `os.Exit` skips `defer`s and cannot be tested.
- `signal.NotifyContext`: turns Ctrl-C and SIGTERM into a cancelled context.
- `context.AfterFunc(ctx, stop)`: after the first Ctrl-C, a second one kills the process normally.
- `workers.Go(...)`: starts a goroutine and counts it in the WaitGroup.
- `pipeline` is a separate context, so that stopping goes in order: tell clients 1001, finish HTTP
  requests, wait for the handlers, then stop the simulator and the hub.
- `errors.Join`: combines errors and returns nil if all of them are nil.
