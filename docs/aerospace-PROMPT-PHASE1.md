I'm starting Project 4 of my 30-day sprint: a Geofence Breach & Telemetry Monitor (Go WebSocket telemetry server + Expo/React Native monitor app, simulated drone). Today is Phase 1 of 5.

READ FIRST, in full, before writing any code: docs/PROJECT.md, docs/SPEC.md, docs/PHASE1.md. If they are not in the repo yet, create a folder `geofence-monitor/` with `docs/` and ask me to paste them. Treat SPEC.md as the contract. If you think the spec is wrong, say so with evidence; don't silently deviate.

RULES
1. Scope: only what PHASE1.md lists. No geofence maths, no state machine, no alerts, no mobile app, no Dockerfile. If tempted, stop and tell me.
2. Toolchain first: run `go version`. I need Go 1.27.5 or newer (my last project used 1.25.2). If it's older, tell me how to upgrade and wait. Then run `go list -m -versions github.com/coder/websocket`, use the newest version, and print what you chose. Before using any API from coder/websocket or Go 1.27, check its docs or `go doc` rather than relying on memory.
3. I'm new to Go. For every file you create, explain anything non-obvious line by line (goroutines, channels, select, contexts, interfaces, struct tags, error handling). Also tell me the API-design reason behind each decision (why a `Source` interface, why latest-wins telemetry, why the simulator takes an injected clock).
4. Pure packages first (`telemetry`, then `sim`), each with table tests, before any networking. Units follow SPEC §1 exactly; test the `vz` sign (climb = negative) and `hdg 65535 → null`.
5. The simulator must be deterministic (seeded `math/rand/v2` PCG, injected clock, no `time.Now()` inside it). Prove it: same seed → identical 300 frames. Use `testing/synctest` so a 60-second 5 Hz run takes milliseconds.
6. Do not assert on JSON error message text in tests (Go 1.27's encoding/json is json/v2 and messages differ).
7. After the tests pass, do planted-bug checks: introduce 5 deliberate bugs one at a time (e.g. wrong vz sign, heading 0 instead of null, time.Now() in the sim, per-client marshal, off-by-one in the tick count), show that a test fails for each, then revert. Report caught/missed honestly.
8. Quality gates before you say "done": `gofmt -l .` empty, `go vet ./...`, `go test -race -count=1 ./...`. Show me the real output, not a summary.
9. Never invent numbers or results. If something can't be verified (no Docker, no network), say so.
10. This is a portfolio simulation, not a flight-safety system. Put that line in the README stub today.

DELIVERABLE FOR TODAY
`go run ./cmd/server` serves /healthz, and /ws sends `hello`, 5 Hz `telemetry` (state always "UNKNOWN"), 1 Hz `heartbeat`, and answers `ping` with `pong`. Ctrl-C closes clients with 1001. A 100-client connect/disconnect test shows no goroutine leak.

END OF SESSION
Give me: what was built, test output, the mutation table, the three things I should be able to explain in an interview, and what Phase 2 starts with. Commit with a clear message.
