# Geofence Breach & Telemetry Monitor

**This is a portfolio simulation, not a flight-safety system.** It simulates a drone and monitors it
against a made-up geofence. It is not certified, has not been validated against real flights, and
must not be used to plan, authorise or monitor real aircraft operations.

Status: **Phase 4 of 5.** A Go server checks every position of a simulated drone against a geofence and
streams telemetry and alerts over WebSocket. An Expo app shows the drone on a map, buzzes on a breach, and
after a lost connection asks for the alerts it missed. If the link or the data is not trustworthy, the app
says so and never shows the last state as if it were current.

## Run the server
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

## Run the app
Needs Node 24 and Expo Go for SDK 58 on a phone in the same network.

```
make serve                          # terminal 1
cd mobile && npm install && npx expo start      # terminal 2, then scan the QR code
```

The app looks for the server on the computer that runs Expo, port 8080. Another address can be set in the
app under Settings, or with `EXPO_PUBLIC_SERVER_URL`.

The fence on the map is invented, even though the streets under it are real. The map always says so.

## Test it
`make check` runs gofmt, `go vet` and the Go tests with the race detector. `make check-app` runs the type check,
lint and tests of the app. Both sides test against the same messages in `fixtures/protocol`.

These take longer and are run by hand:

```
make fuzz                           # random input, one minute per target
make chaos                          # kills and restarts a real server under the app's connection code
make loadtest                       # 50 clients for a minute, against a server that is already running
```

`go run ./cmd/loadtest -help` lists its options, such as clients that never read. For more than 50 clients, start
the server with a higher `MAX_CLIENTS`.

`npm audit` reports 22 moderate findings. They are in Expo's own build tools and in Jest, which run on the
developer's computer and are not part of the app. The offered fix would install Expo 52, so it was not applied.

## Documents
[Project](docs/aerospace-PROJECT.md) · [Spec](docs/aerospace-SPEC.md) ·
[Day 1 notes](docs/notes/day1.md) · [Day 1 code walkthrough](docs/notes/day1-walkthrough.md) ·
[Day 2 notes](docs/notes/day2.md) · [Day 2 code walkthrough](docs/notes/day2-walkthrough.md) ·
[Day 2 planted bugs](docs/notes/day2-mutations.md) ·
[Day 3 notes](docs/notes/day3.md) · [Day 3 code walkthrough](docs/notes/day3-walkthrough.md) ·
[Day 3 planted bugs](docs/notes/day3-mutations.md) ·
[Day 4 hardening notes](docs/notes/day4-hardening.md) · [Day 4 planted bugs](docs/notes/day4-mutations.md)
