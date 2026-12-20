# Day 2 notes (2026-12-19)

## Three things to explain in an interview
1. **One number decides everything.** Every rule (fence, no-fly zones, ceiling, floor) becomes one signed
   distance in metres. The state machine only sees that number, so it is small enough to test fully.
2. **Quick to alarm, slow to clear.** 16 ticks of jitter on the boundary give 2 alerts and not 16. A
   missed breach costs far more than a warning that lasts a second longer.
3. **Alerts cannot get lost without anyone noticing.** They have numbers. A client that falls behind is
   disconnected, not skipped, and resumes from its last number. If the server no longer has them, the
   first alert says `gap`.

## Vectors
All 18 planar vectors, all 7 geographic ones and all three §5.1 sequences passed on the first run. No
expected value was changed. The geographic ones are within 0.005 m of the spec.

## Choices the spec leaves open
- Scenario files are in `backend/internal/sim/scenarios/`, not in `fixtures/scenarios/` as PROJECT.md
  says. `go:embed` cannot reach outside the module (the same reason as `fence.json`).
- `east_breach` starts 1 cm further east and flies out at 9.999 m/s. Several §5.1 ticks are exactly on a
  threshold, and positions are rounded to about 1 cm, so the plain numbers would be a tick late.
- A client's alerts are held until it sends `resume`, for at most one second.
- A replay counts as one entry in the 64-entry alert queue (see below).
- While the state is UNKNOWN, `reasons` is empty as well as `clearance_m` being null.
- An alert to UNKNOWN carries the last trusted position.
- A no-fly zone may not touch the fence; "fully inside" is taken strictly.
- `error` has a second code, `bad_message`, for input that is not valid JSON.
- `SIM_TOKEN` must have at least 16 characters. The scenario endpoint allows one request per second.
- Starting a scenario does not reset the state machine, because the engine cannot know it is a simulator.

## For the spec
- **§7 and §8 conflict.** Replaying up to 200 alerts through a queue of 64 would disconnect a client that
  missed 65 or more, every time it resumed. Solved by queueing a replay as one batch.
- **Overlapping no-fly zones have a seam.** "0 within 1e-6 m of any edge" also applies to an edge of zone
  A that lies deep inside zone B. Measured: 1 m either side is -1 m, exactly on the line is 0, so not a
  breach. It is 2 micrometres wide, and the demo fence has one zone. Validation could reject overlaps.
- **§9 lists `/v1/fence` and `/v1/state`,** but no phase checklist does. Not built.

## Settled on day 3
- The replay batch is now in SPEC §7.
- Overlapping zones are allowed, and the formula changed instead: every polygon gives its own signed
  distance and the worst one wins (SPEC §3.2). The seam point now measures -50 m. Old and new formulas
  gave exactly the same number at all 301,101 points of a 1.5 m grid over the demo fence.
- `/v1/fence` and `/v1/state` are built.
