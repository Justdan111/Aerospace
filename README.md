# Geofence Breach & Telemetry Monitor

**This is a portfolio simulation, not a flight-safety system.** It simulates a drone and monitors it
against a made-up geofence. It is not certified, has not been validated against real flights, and
must not be used to plan, authorise or monitor real aircraft operations.

Status: **Phase 2 of 5.** A Go server checks every position of a simulated drone against a geofence and
streams telemetry and alerts over WebSocket. The state is `INSIDE`, `WARNING`, `BREACH` or `UNKNOWN`, and
an alert is sent only when it changes. A client that reconnects can ask for the alerts it missed. The
phone app comes in Phase 3.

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
| `SIM_SCENARIO` | `patrol` | see below |
| `MAX_CLIENTS` | 50 | further clients get a 503 |
| `ALLOWED_ORIGINS` | none | comma-separated browser origins allowed besides the server's own host |
| `SIM_TOKEN` | none | turns on the scenario endpoint; at least 16 characters |

Scenarios: `patrol`, `east_breach`, `exclusion_entry`, `ceiling_breach`, `gps_dropout`, `link_loss`,
`jitter_hover`. To see a breach, start with `SIM_SCENARIO=east_breach make run`; it takes about 8 seconds.
With `SIM_TOKEN` set you can also switch while it runs:

```
curl -X POST localhost:8080/v1/sim/scenario -H "Authorization: Bearer $SIM_TOKEN" -d '{"name":"ceiling_breach"}'
curl 'localhost:8080/v1/alerts?since=0'
```

## Test it
`make check` runs gofmt, `go vet` and the tests with the race detector.

## Documents
[Project](docs/aerospace-PROJECT.md) · [Spec](docs/aerospace-SPEC.md) ·
[Day 1 notes](docs/notes/day1.md) · [Day 1 code walkthrough](docs/notes/day1-walkthrough.md) ·
[Day 2 notes](docs/notes/day2.md) · [Day 2 code walkthrough](docs/notes/day2-walkthrough.md) ·
[Day 2 planted bugs](docs/notes/day2-mutations.md)
