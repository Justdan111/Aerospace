# Phase 2 (Day 2) — Geofence engine, state machine, alerts, resume

Read first: SPEC.md §2, §3, §5, §7, §8 (alert queue), §10.

## Goal
The server classifies every frame, emits **one alert per state transition**, replays missed alerts on resume, and
the simulator's scripted scenarios produce **exactly** the expected transition lists. Everything provable offline, no sleeping.

## Checklist
### Geometry (`internal/geo`, pure)
- [ ] `Frame` projection (to/from local metres), tested against the SPEC §3.5 vertex table (round trip ≤ 0.05 m).
- [ ] `segDist` (point to segment), `rayInside` with the half-open rule, `windingInside` as an **independent** implementation.
- [ ] Test: ray vs winding agree on a dense grid across the L-shape + notch (0 disagreements) — and the points on vertices/edges listed in SPEC §3.4.
- [ ] `signedDistance(P)` per polygon (+inside, −outside, 0 within 1e-6 m); horizontal clearance = min(sd(inclusion), min over exclusions of −sd(E)) (SPEC §3.2).

### Fence (`internal/fence`, pure)
- [ ] Config + validation (SPEC §3.1): self-intersection, vertex count 3..70, exclusion inside inclusion, 20 km bound, alt ordering. Table-test valid *and* each invalid case; assert on error *kind*, not text.
- [ ] `Eval(lat, lon, relAlt) → {Clearance, Reasons}` implementing SPEC §3.2.
- [ ] **All 18 planar vectors (§3.4) and all 7 geographic vectors (§3.5)** as table tests. If one fails, decide by hand whether the code or the vector is wrong, and write down which.

### State machine
- [ ] `Tracker.Step(valid, clearance) → (state, transition?)` implementing SPEC §5 exactly. Pure; no clock, no goroutines.
- [ ] Replay the three verified sequences from §5.1 (out-and-back east breach, 16-tick boundary hover = exactly 2 transitions, UNKNOWN handling incl. straight-to-BREACH).
- [ ] Property-style test: for random clearance sequences the tracker never emits two identical consecutive states and only goes BREACH→INSIDE directly when the last `clear_ticks` clearances were all ≥ `hyst` and the current one is ≥ `warn+hyst` (SPEC §5). Add one hand-written sequence that exercises exactly that path.

### Engine and hub wiring
- [ ] Engine goroutine: Source → validate → Eval → Tracker → publishes `telemetry` (now with real `state`, `reasons`, `clearance_m`) and `alert` on transition. Watchdog: no frame for 1.5 s → `Step(false, 0)`. Test with `synctest`.
- [ ] Alert ring buffer (200), strictly increasing `seq`; `GET /v1/alerts?since=`.
- [ ] Per-client bounded alert queue (64) + 4001 on overflow (full hardening in Phase 4, but the queue exists now).
- [ ] `resume` handling (SPEC §7): same-instance replay, instance change, gap flag.
- [ ] Scenarios from SPEC §10 each with an expected transition list; run through the **real** engine under `synctest`; compare exactly.
- [ ] Control endpoint `POST /v1/sim/scenario` — 404 when `SIM_TOKEN` unset; constant-time token compare; rate limit; body cap.

### Mutation checks (planted bugs)
Apply each SPEC §12 mutation one at a time, run the tests, record caught/missed in `docs/notes/day2-mutations.md`, restore. Aim for every mutation caught; if one escapes, write the missing test, don't excuse it.

## What "done" looks like
- `go test -race ./...` green; vectors and sequences match SPEC; mutation table shows every planted bug caught (or an honest list of what escaped and the tests added).
- Running the server with `east_breach` and a WebSocket client shows `alert` messages exactly at the §5.1 ticks; reconnecting with `resume {last_alert_seq: n}` replays the missed ones.

## Explicitly NOT today
The mobile app; predicted breach/look-ahead; multi-polygon inclusion; persistence; auth beyond the sim token; load testing.

## Traps
- Testing "on the boundary" with lat/lon (impossible to hit exactly); do it in planar metres.
- Evaluating only the polygon the point is inside rather than all edges.
- Emitting alerts per tick; resetting the clear counter wrongly; letting UNKNOWN fall back to the previous state.
- Treating `alt_min` as active during takeoff (it is nil by default, on purpose).