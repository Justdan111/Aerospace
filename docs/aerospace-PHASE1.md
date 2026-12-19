# Phase 1 (Day 1) — Go server, telemetry model, deterministic simulator, live stream

Read first: PROJECT.md, SPEC.md §1, §4, §6 (hello/telemetry/heartbeat only), §8, §9, §10 (`patrol`).

## Goal
By tonight: `go run ./cmd/server`, then `websocat ws://localhost:8080/ws` (or a 20-line Go client) shows
`hello`, 5 Hz `telemetry`, 1 Hz `heartbeat`, and `curl localhost:8080/healthz` works. **No geofence logic yet** —
`state` is always `"UNKNOWN"` in this phase. Time-dependent code is testable without sleeping.

## Why this order
The geofence engine is useless until it has a trustworthy stream to chew on, and the stream's *shape*
(units, signs, clocks) is where the quiet bugs live. Fix the data model first.

## Checklist
### Toolchain (do this before anything else)
- [ ] `go version` is **1.27.5 or newer**. Your last project used 1.25.2; upgrade (https://go.dev/dl/). Say what you found.
- [ ] `mkdir geofence-monitor && cd geofence-monitor && git init`; copy docs into `docs/`.
- [ ] `go mod init geofencemonitor/backend` inside `backend/`; `go` directive 1.27.
- [ ] `go list -m -versions github.com/coder/websocket` — add the newest version. Print and record it.
- [ ] `.gitignore`, `Makefile` (or `justfile`) with `test`, `race`, `vet`, `fmt`, `run`.

### Pure packages first
- [ ] `internal/telemetry`: wire struct + domain struct + conversion functions + frame validation (SPEC §1).
  Table tests: every conversion, `vz` sign (climb = negative), `hdg 65535 → nil`, round-trip error ≤ 5e-8°, NaN/Inf rejection.
- [ ] `Source` interface: `Run(ctx, out chan<- Frame) error`. Document in a comment why the engine will never know which implementation it has.
- [ ] `internal/sim`: `SimSource` with an injected **clock** and **seeded RNG** (`math/rand/v2` with `rand.New(rand.NewPCG(seed, seed))`). Scenario `patrol`: a closed path ≥ 60 m from all fence edges. Waypoints are lat/lon constants in the scenario, with a comment pointing to SPEC §3.5 (there is no fence package yet). Optionally create `backend/internal/fence/fence.json` today as a data file only; no loading code until Phase 2.
  - Kinematics: position integrates velocity; heading derived from velocity; speed ~10 m/s; small seeded noise (σ ≈ 0.3 m).
- [ ] **Determinism test:** same seed → byte-identical frame sequence for 300 ticks. Different seed → different.
- [ ] **Fake-clock test with `testing/synctest`:** 300 ticks at 5 Hz complete in simulated 60 s, `time.Since == 60s`, test runs in milliseconds. (Proven to work on Go 1.25.1; confirm on your 1.27.5.)

### Server skeleton
- [ ] `cmd/server/main.go`: config from env (`PORT` default 8080, `TICK_HZ`, `SIM_SCENARIO`, `MAX_CLIENTS`), `slog` JSON logs, `signal.NotifyContext` for SIGTERM/SIGINT, graceful shutdown (close WebSockets with 1001).
- [ ] `http.Server` with `ReadHeaderTimeout`, `IdleTimeout`; `ServeMux` with method patterns (`"GET /healthz"`).
- [ ] `/healthz` returns status, `instance_id`, uptime, client count.
- [ ] `internal/api`: `hello` (with `"fence": null`, `latest_alert_seq: 0`, `state: "UNKNOWN"` today; record this in day-1 notes) / `telemetry` / `heartbeat` message structs with `v:1`; golden JSON in `fixtures/protocol/` (will be reused by the app).
- [ ] `internal/hub` (minimal): one goroutine owns the client set; register/unregister; broadcast **latest-wins** telemetry. (Alert queue arrives in Phase 2 — leave a clearly marked TODO, don't build it.)
- [ ] `/ws` with `coder/websocket`: `Accept` with origin config, send `hello`, then stream; per-client write timeout 5 s; read loop discards but enforces 4 KB limit and answers `ping` with `pong`.
- [ ] Prove no goroutine leak: connect and disconnect 100 clients in a test, then check `runtime.NumGoroutine()` returns near baseline (poll briefly; don't `Sleep` blindly).
- [ ] `gofmt -l .` empty, `go vet ./...`, `go test -race -count=1 ./...` all green.

### Learning (the point of the sprint)
- [ ] For every new Go file, Claude Code gives a short line-by-line explanation of anything non-obvious (channels, `select`, contexts, interface satisfaction, struct tags).
- [ ] Write `docs/notes/day1.md`: three things you'd explain in an interview (e.g. why `Source` is an interface; why telemetry is latest-wins; why the sim takes a clock).

## What "done" looks like
- Terminal 1 `go run ./cmd/server`, terminal 2 a WebSocket client prints `hello` then ~5 telemetry messages/second; `Ctrl-C` on the server makes the client see a clean close (1001), no stack trace.
- `go test -race ./...` green; the determinism and synctest tests exist and pass.
- You can say, from your own run, what happens when you kill a client mid-stream.

## Explicitly NOT today
Geofence maths, state machine, alerts, resume, the mobile app, Dockerfile, auth, scenario control endpoint, MAVLink library.

## Traps
- `vz` sign. `heading` unknown must be `null`, not `0`.
- Using `time.Now()` inside the simulator (kills determinism and testability).
- Marshaling per client instead of once.
- Writing to a socket from more than one goroutine without the library's guarantees; read the coder/websocket docs on concurrent writes rather than assuming.
- Asserting on JSON error strings (Go 1.27 json/v2 changed messages).
