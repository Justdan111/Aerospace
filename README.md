# Geofence Breach & Telemetry Monitor

**This is a portfolio simulation, not a flight-safety system.** It simulates a drone and monitors it
against a made-up geofence. It is not certified, has not been validated against real flights, and
must not be used to plan, authorise or monitor real aircraft operations.

Status: **Phase 1 of 5.** A Go server streams simulated drone telemetry over WebSocket. There is no
geofence logic yet, so every message says `"state":"UNKNOWN"`.

## Run it
Needs Go 1.21 or newer; `go.mod` makes it download and use Go 1.27.5.

```
make run                            # or: cd backend && go run ./cmd/server
curl localhost:8080/healthz
```

Watch the stream with `websocat ws://localhost:8080/ws`, or with Node 22+ and nothing to install:

```
node -e 'const w=new WebSocket("ws://localhost:8080/ws");w.onmessage=e=>console.log(e.data);w.onclose=e=>console.log("closed",e.code)'
```

| Variable | Default | Meaning |
|---|---|---|
| `PORT` | 8080 | |
| `TICK_HZ` | 5 | telemetry rate, 1..50 |
| `SIM_SCENARIO` | `patrol` | the only scenario so far |
| `MAX_CLIENTS` | 50 | further clients get a 503 |
| `ALLOWED_ORIGINS` | none | comma-separated browser origins allowed besides the server's own host |

## Test it
`make check` runs gofmt, `go vet` and the tests with the race detector.

## Documents
[Project](docs/aerospace-PROJECT.md) · [Spec](docs/aerospace-SPEC.md) ·
[Day 1 notes](docs/notes/day1.md) · [Day 1 code walkthrough](docs/notes/day1-walkthrough.md)
