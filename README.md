# Geofence Breach & Telemetry Monitor

> **Disclaimer.** This is a portfolio project that simulates a drone and monitors it against a made-up
> geofence. It is not a flight-safety system, is not certified, has not been validated against real
> flights, and must not be used to plan, authorise or monitor real aircraft operations. Follow your local
> aviation authority's rules for real drones. **Simulation only, fictional fence, not validated against
> real flights.**

A Go server checks every position of a simulated drone against a geofence, five times a second, and
streams telemetry and alerts over WebSocket. An Expo (React Native) app shows the drone on a map, buzzes
on a breach, and after a lost connection asks for the alerts it missed. When the link or the data can't be
trusted, the app says so. It never shows the last state as if it were current.

**Live server:** `wss://geofence-monitor.onrender.com/ws` · health: <https://geofence-monitor.onrender.com/healthz>
(Render free tier: if nobody has used it for 15 minutes it is asleep, and the first request takes about a minute.)

## The problem
A drone operator watching a fence needs three things the naive version gets wrong:
1. **No alert storms.** GPS jitter on a boundary must not produce one alert per tick.
2. **No false comfort.** A dead link, a lost GPS fix or nonsense data must never be shown as "inside".
3. **No lost alerts.** A phone that drops off the network (lift, tunnel, airplane mode) must get the
   breaches it missed when it comes back, once each, even if the server restarted meanwhile.

## Demo
<!-- Video: upload through GitHub's editor (drag and drop here); it becomes a user-attachments link. -->
_Demo video coming: normal patrol → east_breach (red banner + haptic) → airplane mode (OFFLINE, never
"inside") → back online (missed alert replayed)._

## Architecture
```mermaid
flowchart LR
  subgraph Server["Go server (one process, Render free tier)"]
    SIM["SimSource<br/>5 Hz, deterministic<br/>MAVLink-shaped frames"] -->|Frame| ENG
    ENG["Engine (one goroutine)<br/>order · validate · jump check<br/>project → clearance → state machine<br/>1.5 s stale watchdog"]
    ENG -->|telemetry, latest-wins| HUB
    ENG -->|alerts, never dropped| HUB
    HUB["Hub<br/>ring buffer of 200 alerts<br/>per client: 1 telemetry slot + 64-alert queue"]
    HUB --> WS["/ws WebSocket<br/>hello · telemetry · alert · heartbeat<br/>ping every 10 s"]
    HTTP["/healthz · /v1/fence · /v1/state<br/>/v1/alerts · POST /v1/sim/scenario (token)"]
  end
  WS <-->|"wss:// JSON, resume {instance_id, last_alert_seq}"| APP
  subgraph Phone["Expo app"]
    APP["ConnectionManager<br/>backoff · 10 s hello timeout · 15 s silence<br/>resume + de-dup by (instance_id, seq)"] --> UI["Map · HUD · alert banner + haptics<br/>Alerts list · Settings"]
  end
```

The engine only ever holds a `Source` interface. A real MAVLink link would replace `SimSource`
without touching the engine (see "What's next").

## Run it
### Server
Needs Go 1.21+; `go.mod` makes it fetch and use Go 1.27.5.
```
make run                                   # or: cd backend && go run ./cmd/server
curl localhost:8080/healthz
```
Or with Docker (multi-stage, static binary, distroless, non-root, 16 MB):
```
docker build -t geofence-monitor .
docker run -p 10000:10000 -e SIM_TOKEN=$(openssl rand -hex 24) geofence-monitor
```

| Variable | Default | Meaning |
|---|---|---|
| `PORT` | 8080 (10000 in Docker) | listens on all interfaces |
| `TICK_HZ` | 5 | telemetry rate, 1..50 |
| `SIM_SCENARIO` | `patrol` | starting scenario |
| `MAX_CLIENTS` | 50 | further clients get 503 |
| `ALLOWED_ORIGINS` | none | extra browser origins (native apps need none) |
| `SIM_TOKEN` | none | turns on the scenario endpoint (≥ 16 chars); unset → 404 |

Scenarios: `patrol`, `east_breach`, `exclusion_entry`, `ceiling_breach`, `gps_dropout`, `link_loss`,
`jitter_hover`. Switch while it runs (needs the token):
```
curl -X POST localhost:8080/v1/sim/scenario -H "Authorization: Bearer $SIM_TOKEN" -d '{"name":"east_breach"}'
curl 'localhost:8080/v1/alerts?since=0'
```
Watch the raw stream with Node 22+ and nothing to install:
```
node -e 'const w=new WebSocket("wss://geofence-monitor.onrender.com/ws");w.onmessage=e=>console.log(e.data)'
```

### App
Needs Node 24 and **Expo Go from the App Store / Play Store** (it is on SDK 58, like this project; Expo
says the store apps move to SDK 59 in early January 2027, and then this project must be upgraded too).
```
cd mobile && npm install && npx expo start      # scan the QR code with the camera (iOS) or Expo Go (Android)
```
The app connects to the live Render server by default. For a server on your laptop:
`EXPO_PUBLIC_SERVER_URL=ws://<laptop-ip>:8080/ws npx expo start`, or change it under Settings.

## The six design decisions
1. **One metric: signed clearance.** Every position becomes one number in metres: how far inside the
   rules (positive), on a boundary (0), or outside (negative). Fence distance and altitude margin are
   folded into one `min()`, so the state machine sees a single number.
2. **Fail loud: unknown is not safe.** No fix, a stale stream, a dead link or impossible data gives
   `UNKNOWN` and an alert, never "still inside". (ArduPilot treats an undeterminable altitude as a breach.)
3. **Raise fast, clear slow.** One bad tick raises `BREACH`. Clearing needs 10 m of margin for 5
   consecutive ticks. A boundary hover gives exactly 2 transitions where a naive classifier gives ~16.
4. **Alerts are transitions; telemetry is latest-wins.** A slow client may miss telemetry frames (the
   next one supersedes them); alerts are never dropped. A client too slow for alerts is disconnected and
   resumes from the ring buffer.
5. **Three meanings of "alive".** Transport (is the socket delivering anything?), data freshness (age of
   the last telemetry, on the phone's own clock) and vehicle link (watchdog + GPS fix). Shown separately.
6. **Planar maths on a local frame; the boundary is clearance 0.** Lat/lon are projected to metres around
   the fence centre (error 3 mm at fence scale). On the boundary is `WARNING`; a breach needs a *strictly*
   negative clearance.

## State machine
```mermaid
stateDiagram-v2
  [*] --> UNKNOWN
  UNKNOWN --> INSIDE: 3 valid ticks, c > 40 m
  UNKNOWN --> WARNING: 3 valid ticks, 0 ≤ c ≤ 40 m
  UNKNOWN --> BREACH: 3 valid ticks, c < 0
  INSIDE --> WARNING: c ≤ 40 m
  INSIDE --> BREACH: c < 0
  WARNING --> INSIDE: c ≥ 50 m (40 + 10 hysteresis)
  WARNING --> BREACH: c < 0
  BREACH --> WARNING: 5 ticks with c ≥ 10 m, then c < 50 m
  BREACH --> INSIDE: 5 ticks with c ≥ 10 m, then c ≥ 50 m
  INSIDE --> UNKNOWN: invalid / stale / jump
  WARNING --> UNKNOWN: invalid / stale / jump
  BREACH --> UNKNOWN: invalid / stale / jump
```
`c` is the signed clearance; "invalid" covers no 3D fix, out-of-range values, NaN, a frame more than
`3 × speed × dt + 10 m` from the last one, and 1.5 s without frames. An alert is sent only when the state
changes. Exact rules and test vectors: [SPEC §5](docs/aerospace-SPEC.md).

## How it was tested
| | Count | What |
|---|---|---|
| Go tests | 129 top-level (427 with subtests) | spec vectors (planar and geographic), §5.1 sequences, every scenario through the real engine, protocol, resume, abuse, slow clients, `-race` |
| App tests | 137 (Jest) | connection manager, parser, store, screens, against the same golden protocol fixtures as Go |
| Chaos test | 5 | the app's real connection code against a real server killed 4 times (`kill -9` and clean) and cut 8 times: no alert lost, none duplicated |
| Fuzzing | 5 targets, 1.2–13.6 M inputs each | found one bug (fix type 266 accepted), fixed and kept as a regression input |
| `govulncheck` | | no vulnerabilities |

**Planted-bug (mutation) checks:** each bug planted alone in a copy of the code, then all tests run.
- Server: **25 of 26** of the original list caught. The miss is `>=` on *both* ends of the ray rule, which
  is an equally valid half-open rule, not a bug. Day 4 hardening: **28 of 28**, one of them (a jump's new
  position never becoming the reference) only after a missing test was added.
- App: **26 of 26** caught.
- Phase 5: 4 of 4 for the scenario-switch fix, 2 of 2 for the restart notice.

**Phase 4 numbers (loopback, my laptop:** an 8-core Mac, server and clients on the same machine; a real
network adds delay and loss**):**

| Clients for 60 s | median gap | p99 | max | CPU (of one core) | peak memory |
|---|---|---|---|---|---|
| 50 (default limit) | 200.0 ms | 208.4 ms | 239.7 ms | 1.4% | 18 MB |
| 1,000 | 200.0 ms | 223.4 ms | 251.7 ms | 15.4% | 88 MB |
| 10,000 (max allowed) | 199.5 ms | 364.1 ms | 523.7 ms | 121.7% | 727 MB |

A client that connects and never reads was held for **313–410 s** with the 5 s write timeout alone (a
write that "succeeds" only means the kernel took the bytes). With a WebSocket ping every 10 s it is
dropped after **25 s**; other clients stayed at 5 Hz throughout.

**On Render (free tier):** _pending, filled in after deployment: wss from laptop and phone on cellular,
whether Render's proxy answers pings itself, idle and cold-start behaviour, redeploy while connected, 20
clients for 60 s._

## Known limitations
- **Simulation only.** No real vehicle or MAVLink link; fictional fence; not validated against flights.
- **10 m jump floor.** A position is a "jump" only if it is more than `3 × speed × dt + 10 m` from the last
  one. The 10 m stops GPS noise on a hovering drone from tripping it, so **a wrong position closer than
  10 m goes unnoticed.**
- **No per-address connection limit.** One machine can take all 50 slots. Behind Render's proxy the remote
  address is the proxy's, so a fix would have to trust `X-Forwarded-For` from Render only. Not built.
- **`npm audit`: 22 moderate findings**, all in `glob`/`minimatch` inside Jest and Expo's build-time
  `@expo/fingerprint`. They run on the developer's machine, not in the app. The offered fix would
  downgrade to Expo 52, so it was not applied.
- **Android release build untested.** Tested in Expo Go and the iOS simulator; an R8/minified Android
  build has not been tried.
- Old or repeated frames are dropped without being counted or logged.
- One drone, one inclusion polygon, alerts in memory only (lost on restart; the app labels them
  "previous session").

## What's next
- **MAVLink via ArduPilot SITL:** a `MAVLinkSource` (gomavlib) reading `GLOBAL_POSITION_INT` and
  `GPS_RAW_INT` from `sim_vehicle.py` on UDP 14550. The frame struct already uses those units.
- **Predicted breach:** project the velocity forward and warn on time-to-breach, not only distance.
- **Multi-drone:** the protocol already carries `drone_id`; one tracker per drone and a hub keyed by it.

## Documents
[Project](docs/aerospace-PROJECT.md) · [Spec](docs/aerospace-SPEC.md) ·
[Day 1](docs/notes/day1.md) ([walkthrough](docs/notes/day1-walkthrough.md)) ·
[Day 2](docs/notes/day2.md) ([walkthrough](docs/notes/day2-walkthrough.md), [planted bugs](docs/notes/day2-mutations.md)) ·
[Day 3](docs/notes/day3.md) ([walkthrough](docs/notes/day3-walkthrough.md), [planted bugs](docs/notes/day3-mutations.md)) ·
[Day 4 hardening](docs/notes/day4-hardening.md) ([planted bugs](docs/notes/day4-mutations.md))
