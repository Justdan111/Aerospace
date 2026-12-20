# Phase 4 (Day 4) — Hardening: slow clients, abuse, races, chaos

Read first: SPEC.md §8, §9, §12.

## Goal
Try to break it, then prove you couldn't. Everything adversarial that a free public WebSocket endpoint will meet.

## Checklist
### Carried over from Phase 3 (do first)
- [ ] Add `server_time` to `alert` (SPEC §5.2): Go struct, golden fixture, TS type and parser, Alerts tab shows "at HH:MM:SS (server)". A test proves it is never used in data-age maths.
- [ ] A permanent "SIMULATED DATA · fictional fence" badge on the map that can't be dismissed. On iOS use `mapType="mutedStandard"` so real street labels don't draw the eye, and turn points of interest off. The fence sits over real streets, and anyone watching the recording must not think it marks a real restricted area.

### Backpressure and fan-out
- [ ] Test: a client that connects and never reads. Producer rate stays 5 Hz (measure), other clients unaffected, the stuck client is closed with 4001 within a bounded time, memory stays flat.
- [ ] Alerts never dropped for healthy clients under a burst (scenario that flaps hard); latest-wins telemetry drops are counted and exposed in `/healthz` (`dropped_telemetry`).
- [ ] `cmd/loadtest`: N (50 → MAX_CLIENTS) clients for 60 s; report p50/p99 inter-arrival, drops, CPU/RSS. Record numbers honestly, including where it degrades.

### Abuse and malformed input
- [ ] Table-driven bad messages: invalid JSON, oversize (>4 KB → close 1009), unknown `type`, wrong `v`, huge `last_alert_seq`, negative numbers, NaN-ish strings, repeated `resume`. None panics; each gets `error` or a close code.
- [ ] Connection cap (503), per-client inbound rate limit (1008), origin check, header/idle timeouts. Verify with a slowloris-style partial-header test.
- [ ] Sim control endpoint: wrong/missing token, unset token (404), body-size cap, rate limit; token compare is constant-time.
- [ ] Fuzz (`go test -fuzz`) frame validation and the message parser for ~60 s each; keep any corpus that found something.

### Data-quality and engine edge cases
- [ ] Frames with NaN/Inf, lat 91, `hdg` 40000, `Fix 0`, RelAlt −10000, duplicate/out-of-order `t_boot_ms` (drop older), huge position jump (> speed×dt×3): engine marks invalid or flags, never crashes, never silently treats it as inside.
- [ ] Fence validation fuzz: random polygons, including self-intersecting ones, are rejected, not evaluated.
- [ ] Time: watchdog tests for 1.4 s vs 1.6 s gaps under `synctest`.

### Correctness tooling
- [ ] `go test -race -count=20 ./...` clean. `go vet`, `gofmt -l`, **`govulncheck ./...`** clean on Go 1.27.5 (list any finding and what you did).
- [ ] Goroutine-leak test after shutdown with N clients.
- [ ] Chaos script: kill/restart the server while the app is connected and while alerts are mid-stream; app recovers; no duplicate alerts displayed (dedupe by `(instance_id, seq)`).
- [ ] Mobile: release build check (`npx expo export` or a prebuild sanity build if you can; note SDK 58's R8-on-by-default for Android release builds), `tsc`, lint, tests.

### Mutation checks (round 2)
Re-run the SPEC §12 list plus new ones for this phase (hold mutex across socket write; unbounded alert queue; forget the body cap; accept `v:2`). Record caught/missed.

## What "done" looks like
A `docs/notes/day4-hardening.md` with: each attack tried, observed behaviour, fix, and the load-test numbers; all checks green.

## Explicitly NOT today
New features, multi-drone, auth for viewers, deploy.

## Traps
- "Fixing" a slow-client issue by growing buffers (hides it, eventually OOMs).
- Testing only the happy path of `resume`.
- Relying on `time.Sleep` in tests instead of `synctest`.
- Declaring chaos tests "passed" without watching the app.