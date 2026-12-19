# Day 1 notes (2026-12-19)

## Versions
- Go **1.27.5**. The installed `go` is 1.27.4; the `toolchain go1.27.5` line in `backend/go.mod` makes
  it download and use 1.27.5 inside this module. Outside `backend/`, `go version` still says 1.27.4.
- `github.com/coder/websocket` **v1.8.17**, the newest tag (published 2026-12-18).

## Three things to explain in an interview
1. **Why `Source` is an interface.** The consumer only ever sees `Run(ctx, out)`, so it cannot behave
   differently for a simulator and a real autopilot. What the tests prove about one holds for the
   other. The simulator also builds MAVLink-style integers and converts them back, so units, signs
   and rounding are exercised on every tick and not only in unit tests.
2. **Why telemetry is latest-wins.** Each client has a one-message slot, and a new frame replaces an
   unread one. An old position is worthless once a newer one exists, so a queue would only make a
   slow client see the past. It also means the producer never waits for a client. Alerts are the
   opposite (each one matters), so in Phase 2 they get a real queue.
3. **Why the simulator takes a clock and a seed.** Frames depend only on the seed and the number of
   ticks. A failing run can be replayed exactly, and 60 simulated seconds take about 2 ms to test.
   The trap: every `synctest` bubble starts at the same fake instant, so two runs would match even if
   the simulator read `time.Now()`. The determinism test starts its second run at a different time.

## Temporary in Phase 1
- `hello` sends `"fence": null`, `latest_alert_seq` 0 and `state` `"UNKNOWN"`.
- `telemetry` sends `"reasons": []` and `"clearance_m": null`. Null, because 0 would mean "exactly on
  the boundary".
- Anything a client sends other than `ping` is ignored. The `error` reply of SPEC §6 is not built.
- `backend/internal/fence/fence.json` is data only. No code reads it yet.

## Choices the spec leaves open
- `server_time` is an RFC 3339 string in UTC with milliseconds.
- `client_time` is echoed untouched, so the app may send a number or a string.
- Heartbeats have their own one-message slot beside the telemetry slot. Sharing one slot would let
  them overwrite each other.

## For the spec
- **4001 cannot be sent after a write timeout (SPEC §8).** When a write's context expires,
  coder/websocket closes the connection itself ("On any error from any method, the connection is
  closed"). The client sees an abnormal closure (1006), not 4001. 4001 is still possible when the
  alert queue overflows while no write is stuck. The app must treat both as "reconnect and resume".
- **A stuck client is not noticed within 5 s on a real network.** The 5 s write timeout starts only
  once the operating system's socket buffers are full, and 5 Hz telemetry fills them slowly. The test
  uses an unbuffered connection. Phase 4 should measure the real delay.

## What happens when a client is killed mid-stream
Measured: with two clients connected, `kill -9` on one took `/healthz` from 2 clients to 1, and the
other client kept its stream. The server logged the disconnect with an `EOF` from the read loop.
That is the easy case, because the operating system closes the socket. A phone that loses signal
sends nothing, and is only dropped when a write fails.
