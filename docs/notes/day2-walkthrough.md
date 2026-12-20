# Day 2 code walkthrough

Read it next to the code, in this order. Only the non-obvious parts are covered.

## `internal/geo/geo.go`: the geometry

**Projection.** `ToLocal` turns degrees into metres by multiplying by metres per degree. Longitude is
also multiplied by `cos(lat)`, because the lines of longitude get closer together towards the poles.
Treating the earth as flat costs 3 mm at the size of this fence.

**Distance to an edge (`SegDist`).** `t` says how far along the edge the nearest point is: 0 at one
end, 1 at the other. `max(0, min(1, t))` keeps it on the edge. Without that you get the distance to the
endless line through the edge, which is far too small for points beyond its ends.

**Inside or outside (`RayInside`).** Send a ray east and count the edges it crosses. An odd number
means inside.

*Why the half-open rule?* The trouble is a ray that passes exactly through a vertex, where two edges
meet. Count both and you get 2, count neither and you get 0, and either can be wrong. The test
`(a.Y > p.Y) != (b.Y > p.Y)` gives each edge its lower end but not its upper one:
- The boundary passes through the ray's height (one edge above, one below): exactly one edge counts.
- The boundary only touches it (a tip): both edges count or neither does, which is even, so nothing
  changes.
- An edge lying flat along the ray never counts, and there is no division by zero.

**Two methods.** `windingInside` in the test adds up the angle the fence turns through as seen from the
point. It shares no idea with ray casting, so the same mistake is unlikely in both. The grid is lined up
with the vertices on purpose, so that many rays hit the awkward cases.

**Signed distance, and the worst answer wins.** `SignedDistance` answers for one polygon: positive inside,
negative outside. `fence.horizontal` then combines them. Inside the fence is good, so that number counts
as it is. Inside a no-fly zone is bad, so its sign is turned round. The smallest number wins.

*Why look at ALL polygons?* Clearance answers "how far until a rule is broken?". A drone inside the fence
and 30 m from a no-fly square has 30 m of room, even if the outer fence is 200 m away. And if two zones
overlap, a drone on the edge of one can still be deep inside the other, so the first answer is not enough.

**Why `Eps`?** Calculations with decimals are not exact, so "on the line" can come out as
-0.0000000001, and that must not raise a breach. Anything within a thousandth of a millimetre of an edge
is exactly 0, and 0 is a warning and not a breach.

## `internal/fence/config.go`
- `//go:embed fence.json` puts the file inside the program at build time. The line must be directly
  above the variable. `_ "embed"` imports the package only to switch that feature on.
- `AltMinM *float64`: a pointer again, so that "no floor" differs from "a floor at 0 m".
- `Validate() []error` returns every problem, so you can fix them all at once.
- `add := func(...)` is a function made inside another function. It can use `errs` from outside.
- `!(math.Abs(v[0]) <= maxLat)`: the form that also rejects NaN.
- `within`: checking that all corners of a no-fly zone are inside the fence is not enough. In an
  L-shaped fence a long edge can cut across the notch. So no edges may meet at all, and then one corner
  decides for the whole shape.
- `DisallowUnknownFields`: a typo in a key is an error, and not a limit silently left at 0.

## `internal/fence/fence.go`
- `evalLocal` exists so that tests can place a point exactly on an edge. Rounded lat/lon cannot.
- `reasons := []Reason{}`: empty but not nil, so clients get `[]` and not `null`.
- `errors.Join(errs...)`: makes one error out of many. `errors.Is` still finds each of them.

## `internal/fence/tracker.go`: the state machine
*Why is it lopsided?* The two mistakes do not cost the same. A missed breach is the failure this whole
project exists to prevent; an alarm that lasts a second too long costs a glance. So:
- One tick outside is enough for `BREACH`.
- Leaving `BREACH` takes 5 ticks in a row, each with at least 10 m of room. One worse tick starts the
  count again.
- `WARNING` starts at 40 m but ends at 50 m. Without that gap, a drone at 40 m would flicker.

Other lines worth knowing:
- `t.good = 0` in `Step`: progress made in one state never counts in the next.
- `math.IsNaN(c)`: NaN is neither below 0 nor below 40, so `classify` would call it `INSIDE`. That is
  the most dangerous possible answer, so it becomes `UNKNOWN`.
- `BREACH` straight to `INSIDE` happens if the fifth good tick already has 50 m of room.
- `(State, *Transition)`: the second value is nil when nothing changed. That is what makes "one alert
  per change" easy for the caller.

## `internal/engine/engine.go`
- `Sink` is an interface with the two things the engine can say. The tests use a recorder; the program
  uses the API server.
- `type Update struct { ...; Verdict }`: *embedding*. `u.State` works as if the field were declared in
  `Update` itself.
- `stale.Reset(StaleAfter)` on every frame: the timer only goes off after 1.5 s of silence. It is not
  started again afterwards, so one silence gives one alert.
- `lastGood`: an alert about a lost drone says where it was last seen, not where a broken fix puts it.

## `internal/sim/scenario.go`
- `//go:embed scenarios/*.json` with `embed.FS`: a small read-only file system inside the program.
- `panic` in `loadScenarios`: normally wrong for errors, right here. A broken built-in file is a
  programming mistake, and it shows up the first time anything runs.
- `expect` in the files is not read here, so the simulator cannot be influenced by the answer.

## `internal/hub/hub.go`: alerts
- `alerts chan [][]byte`: a queue of *batches*. A replay is one batch, however long. Replayed and live
  alerts share one queue, so they cannot overtake each other.
- `enqueue` with `select`/`default`: try, never wait. If the queue is full the *client* goes, not the
  alert. The client still has an unbroken run up to some number, and can resume from it.
- `close(c.slow)`: closing a channel is how the hub tells the client's goroutine.
- `live`: alerts wait until the client has sent `resume` or a second has passed. Otherwise alert 12
  could arrive before the missed 8 to 11. If the connection then broke, the client would resume from 12
  and never learn about the others.
- `slices.Delete(*r, 0, 1)`: drops the oldest alert. Moving 199 small items is nothing at this rate.

## `internal/api`
- `atomic.Pointer[situation]`: state and alert number are replaced together, as one new object. A reader
  gets the old pair or the new pair, never half of each.
- Two `select`s in `writeLoop`: a `select` picks at random among ready cases, so one alone cannot put
  alerts first. The first asks only for alerts and has a `default`; the second waits for anything.
- `control.go`, `subtle.ConstantTimeCompare`: `==` stops at the first wrong character, so its timing
  tells an attacker how much was right. Hashing first also hides the length.
- The token is checked before the rate limit, so strangers cannot use up the owner's requests. That
  leaves guesses unlimited, so the server refuses to start with a token under 16 characters.
- The scenario route is not registered without a token. Nothing to misconfigure: it is an ordinary 404.
- `Seed *uint64`: tells "no seed sent" from "seed 0".
