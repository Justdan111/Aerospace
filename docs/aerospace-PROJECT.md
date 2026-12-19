# Geofence Breach & Telemetry Monitor

_Last updated 2026-12-19. Stack, library and platform facts were re-checked on this date (see
"What changed since the original plan" and "Sources checked" at the bottom). Geometry numbers in
SPEC.md were computed by running code, not written from memory._

## The real problem
A drone (or any aircraft) must be flagged **the instant** it leaves its approved flight area, or
enters a no-fly zone, or climbs above its ceiling. A human watching a map can't do this reliably
for hours, and a link that silently dies looks exactly like a drone that is behaving. This project
is a ground-station-side monitor: it receives a live telemetry stream, decides on every tick
whether the vehicle is inside its rules, and pushes state changes to a phone with a live map.

## What this is, and what it is not
- **Is:** a Go WebSocket telemetry server + geofence engine, and an Expo/React Native monitor app,
  working against a **simulated** drone whose telemetry has the same shape as MAVLink's
  `GLOBAL_POSITION_INT`.
- **Is not:** a flight controller, a failsafe, or anything certified. Real geofence enforcement
  (RTL, land, hold on breach) lives inside the autopilot (ArduPilot, PX4). This monitor *observes
  and alerts*; it never commands a vehicle. The simulated fence coordinates are a made-up field,
  not a real restricted area, and must not be used to plan or justify a real flight.

## Scope (MVP — do not exceed)
- A simulator that produces 5 Hz telemetry (lat/lon/altitude/velocity/heading/GPS fix) along
  scripted, **deterministic** scenarios (normal patrol, east breach, exclusion-zone entry, ceiling
  breach, GPS dropout, link loss) — no real drone or hardware needed
- A geofence engine: **one inclusion polygon**, **zero or more exclusion polygons**, an altitude
  ceiling (and an optional floor), a warning margin
- A four-state machine per vehicle — `INSIDE`, `WARNING`, `BREACH`, `UNKNOWN` — with hysteresis
- Alerts emitted on **state transitions**, not on every tick; a bounded alert history that a
  reconnecting client can resume from
- A versioned JSON-over-WebSocket protocol with heartbeat, resume and explicit error/close codes
- An Expo app (Expo Go compatible): live map with fence, drone marker and trail; HUD; alert banner
  with haptics; alert list; visible connection state; server URL setting
- Deployed Go server on Render's free tier; README with the disclaimer and honest limits

## Explicitly OUT of scope
- Multiple drones (the protocol carries `drone_id` so this is a non-breaking extension later)
- Real hardware or a real MAVLink link (see "Future", Phase 6)
- Commanding the vehicle in any way (no RTL/land buttons)
- Persistent flight logs or a database (alert history is an in-memory ring buffer)
- Multiple inclusion polygons / union-vs-intersection semantics, 3D (volumetric) fences,
  terrain-following altitude, dynamic fences, wind modelling beyond a constant drift vector
- User accounts. The WebSocket is read-only and public; only the simulator control endpoint has a
  token
- Antimeridian / polar fences (documented limitation, rejected by validation)

If any of these start creeping in, stop. That's a v2, not this sprint.

## The six design decisions (the "why" you will defend in interviews)

1. **One metric: signed clearance.** For every position compute a single number in metres: how far
   *inside the rules* you are (positive), exactly on a boundary (0), or how far *outside* (negative).
   Horizontal fence distance and vertical altitude margin are folded into one `min()`. State is then
   a function of that one number plus history. This keeps the state machine tiny and testable.
2. **Fail loud: unknown is not safe.** No fix, a stale stream, or a dead link produces `UNKNOWN` and
   an alert. It is never silently treated as "still inside". (ArduPilot does the same: if it can't
   determine altitude in the fence's reference frame, the fence is treated as breached.)
3. **Raise fast, clear slow.** One bad tick raises `BREACH` immediately. Clearing needs the vehicle
   to be inside by a margin for several consecutive ticks. GPS jitter on a boundary must not
   produce an alert storm, and a missed breach costs far more than an extra glance. (Same
   asymmetric-cost reasoning as the perimeter project's "on the edge counts as inside".)
4. **Alerts are transitions; telemetry is latest-wins.** Telemetry may be dropped for a slow client
   (the next frame supersedes it). Alerts are never dropped: a client too slow to receive them is
   disconnected and resumes from the ring buffer.
5. **Three different meanings of "alive".** Transport (is the socket delivering *anything*?), data
   freshness (when did the last *telemetry* arrive?), and vehicle link (is the drone itself
   talking?). A server heartbeat proves the first; telemetry age proves the second; the engine's
   watchdog + GPS fix prove the third. The UI shows them separately.
6. **Planar maths on a local frame; the boundary is clearance 0.** Project lat/lon into metres
   around the fence centre (accurate to centimetres at fence scale), run point-in-polygon there,
   and define "on the boundary" as clearance 0, which is a `WARNING`, not a breach. A breach needs
   a *strictly* negative clearance.

## Architecture
```
 ┌──────────────┐   telemetry.Frame    ┌───────────────────────────────────────────────┐
 │ Source       │ ───────────────────▶ │ Engine (one goroutine)                         │
 │  (interface) │                      │  validate → project → clearance → Tracker      │
 │  SimSource   │                      │  watchdog (stale ⇒ UNKNOWN)                    │
 │  [future:    │                      └──────────────┬──────────────────┬──────────────┘
 │  MAVLinkSrc] │                                     │ Frame (encoded   │ Alert (transition)
 └──────────────┘                                     │ once, shared)    │
                                                      ▼                  ▼
                                              ┌──────────────────────────────────┐
                                              │ Hub                               │
                                              │  per-client: latest-wins telemetry │
                                              │  slot + bounded alert queue        │
                                              │  alert ring buffer (resume)        │
                                              └───────┬───────────────┬───────────┘
                                         WS /ws (coder/websocket)     │ HTTP: /healthz /v1/*
                                                      │
                                                      ▼
                         Expo app: ConnectionManager (reconnect, heartbeat, AppState, NetInfo)
                                   → stores (hot telemetry / cold alerts) → Map + HUD + Alerts
```
**Why a `Source` interface now:** the engine must never know whether a frame came from the
simulator or a real autopilot. This is the same seam as `TickSource` in the F1 project. Design it on
Day 1, even though only `SimSource` exists until Phase 6.

## Repo layout
```
geofence-monitor/
  docs/                 PROJECT.md, SPEC.md, PHASE1.md … PHASE5.md, PROMPTS.md
  fixtures/
    scenarios/*.json    scenario scripts + expected transitions
    protocol/*.json     golden protocol messages, used by BOTH the Go and TypeScript tests
  backend/              Go module `geofencemonitor/backend`
    cmd/server/         main.go (wiring, config, graceful shutdown)
    cmd/loadtest/       load-test client (Phase 4)
    internal/geo/       projection, point-in-polygon, signed distance   (pure)
    internal/fence/     config + validation, clearance, Tracker         (pure)
                        fence.json lives HERE (go:embed cannot reach outside the module: no ".." in patterns)
    internal/telemetry/ domain Frame, MAVLink wire model + conversions  (pure)
    internal/sim/       kinematics + scenarios
    internal/hub/       fan-out, conflation, alert ring buffer
    internal/api/       HTTP + WebSocket handlers, protocol messages
    Dockerfile
  mobile/               Expo app (Expo Router)
    src/protocol/       types + parseMessage()
    src/connection/     ConnectionManager (plain TypeScript, no React)
    src/store/          hot telemetry store, cold alert store
    src/screens or app/ Monitor, Alerts, Settings
```
`geo/`, `fence/` and `telemetry/` have no network, no clock and no goroutines. That is deliberate:
the part that must be provably correct is the part with no excuses for not being tested.

## Stack — re-checked 2026-12-19

| Piece | Choice | Why / current status |
|---|---|---|
| Go | **1.27.5** or newer (1.27 released 2026-08-19; 1.27.5 and 1.26.12 released 2026-12-08) | 1.27.5 carries security fixes in `net/http`, `encoding/json` and multipart, all in this server's path. `go 1.27` in `go.mod`. Go 1.25 is out of support. |
| WebSocket (server) | **`github.com/coder/websocket`** (formerly nhooyr). Latest seen: v1.8.16 — run `go list -m -versions github.com/coder/websocket` and take the newest. | `context`-based cancellation, safe concurrent writes, proper close handshake, actively maintained. `gorilla/websocket` is maintained again but has an older API; `golang.org/x/net/websocket` is deprecated. |
| Server HTTP | `net/http` stdlib, `ServeMux` with method patterns | Same reasoning as the triage API: no framework hiding the decisions. |
| Logging / tests | `log/slog`; stdlib `testing`; **`testing/synctest`** (stable since Go 1.25) | `synctest` gives a fake clock: a 60-second, 5 Hz scenario runs in ~2 ms (verified). Go 1.27 adds `synctest.Sleep` and `httptest.NewTestServer`. |
| Geometry | Hand-written (`geo`) | The algorithm *is* the thing being learned. Don't import `orb`/`s2` for the core. |
| Mobile | **Expo SDK 58** (React Native 0.88, React 19.3; released 2026-10-15) | Node 22.13+, 24.3+ or 26+ (odd Node versions unsupported). **SDK 59 is in beta (2026-12-16, RN 0.89), stable expected early January**, and the store Expo Go moves to SDK 59 then. See "Expo Go timing risk". |
| Map | **`react-native-maps`** | Listed as supported in Expo Go for SDK 58. `expo-maps` needs a development build and iOS 17+, so it is not used. |
| Other app libs | `expo-haptics`, `@react-native-community/netinfo`, `@react-native-async-storage/async-storage`, `expo-keep-awake` | All Expo Go compatible; install with `npx expo install`. |
| Deploy | Render free web service, Docker | Free tier facts below. |

### Expo Go timing risk (read before Phase 3)
Store Expo Go supports **one** SDK at a time. It is on SDK 58 now and will move to SDK 59 in early
January. If you reach Phase 3 after that, a fresh SDK 58 project will not open in the store Expo Go.
Options, in order: (1) finish Phase 3 on SDK 58 before the flip, (2) upgrade the app to SDK 59 once
stable (`npx expo install expo@latest` then `npx expo install --fix`, and read the SDK 59 changelog
for breaking changes), (3) use a development build. Say which you took in the Phase 3 notes. The
app deliberately uses only libraries in Expo Go so any of these is a small change.

### Render free tier facts that shape the design
- Spins down after **15 min without an inbound HTTP request or an inbound WebSocket message** (since
  the 2026-02-24 change). Server-to-client pushes do **not** count. Wake-up takes about a minute.
- 750 free instance hours/month, shared; the service may be restarted at any time; filesystem is
  ephemeral.
- Consequences: the app's own 5-second `ping` message doubles as keep-alive while the app is open;
  the app must handle a ~1-minute cold start gracefully; the server must assume restarts
  (hence `instance_id` in `hello`, see SPEC §7); nothing may depend on files persisting.

## Real-world mapping (why this is credible, and where it stops)

| This project | MAVLink / autopilot reality |
|---|---|
| `Frame` fields | `GLOBAL_POSITION_INT`: `lat`/`lon` in degE7 (int32), `alt` and `relative_alt` in mm, `vx`/`vy`/`vz` in cm/s with **vz positive down**, `hdg` in cdeg with `65535` = unknown, `time_boot_ms` |
| Inclusion/exclusion polygons, ceiling/floor | ArduPilot polygon + altitude fences; PX4 inclusion/exclusion geofence plan |
| Warning margin | ArduPilot `FENCE_MARGIN` |
| Altitude relative to home | ArduPilot default altitude-fence frame is above home |
| "No altitude ⇒ treat as breach" | ArduPilot: fence breached if it can't determine altitude in the selected frame |
| Breach *actions* (RTL, land, hold, terminate) | Done by the autopilot. Out of scope here: this project only observes |
| Polygon vertex cap | ArduPilot supports up to 70 polygon points; we cap at 70 too |

## Phases
| Phase | Day | Outcome |
|---|---|---|
| [1](aerospace-PHASE1.md) | 1 | Go server, telemetry model, deterministic simulator, WebSocket streaming of raw telemetry |
| [2](aerospace-PHASE2.md) | 2 | Geofence engine, state machine, alerts, resume — proven with test vectors and planted bugs |
| [3](aerospace-PHASE3.md) | 3 | Expo app: resilient connection, live map, HUD, alerts, haptics |
| [4](aerospace-PHASE4.md) | 4 | Hardening: slow clients, abuse, races, load test, chaos test, data-quality checks |
| [5](aerospace-PHASE5.md) | 5 | Deploy to Render, verify over `wss://`, README, demo clip |

## Future (explicitly not now)
- **Phase 6 — real MAVLink input.** A second `Source` that reads `GLOBAL_POSITION_INT` from
  ArduPilot SITL over UDP using `github.com/bluenviron/gomavlib` (v4 seen on 2026-06-01). SITL runs
  via `sim_vehicle.py`/MAVProxy and exposes UDP 14550. Same engine, same protocol, no app change.
  This is the proof the `Source` seam paid off.
- Predicted breach: extrapolate position along the velocity vector for T seconds and warn *before*
  the margin is crossed (vector maths, directly relevant to the robotics pivot).
- Multiple drones, a position-jump (GPS glitch) detector as a first-class alert type, persisted
  flight logs.

## Interview notes
Be ready to answer, with real numbers from your own runs:
1. **What real problem, for whom?** A ground operator who can't stare at a map for hours and can't
   tell a quiet link from a quiet drone.
2. **Hardest decision?** Treating unknown as a breach-class event, plus raise-fast/clear-slow
   hysteresis so jitter on a boundary doesn't flap (SPEC §5 has the 16-tick jitter test: 2
   transitions, not 16).
3. **What would you add, and why not now?** Real MAVLink via SITL (Phase 6), predicted breach,
   multi-drone. Cut for scope, and the `Source` interface and `drone_id` field are the seams.
Be upfront: simulation only, not a safety system, not validated against real flights.

## What changed since the original plan (2026-12-19 check)
- Original sprint line said "Go WebSocket server + RN/Expo". Now specified: `coder/websocket`, app
  heartbeat (React Native's `WebSocket` gives you no way to observe pongs), resume protocol.
- Go moved to **1.27.5** (security release 2026-12-08); `testing/synctest` is the tool for the
  simulator's time-dependent tests.
- Expo is on **SDK 58**, with **SDK 59 beta** already out and a store Expo Go flip coming in early
  January — new risk, handled above.
- Render changed in 2026-02: inbound WebSocket messages now keep a free service awake. The client
  `ping` message was designed around that.
- `expo-maps` exists but needs a development build; `react-native-maps` is the Expo Go path.

## Sources checked (2026-12-19)
- Go release announcements for 1.27.4 and 1.27.5 (Dec 8, 2026): groups.google.com/golang-announce and openwall.com/lists/oss-security/2026/12/08/7
- Go 1.27 release notes: golang.google.cn/doc/go1.27
- coder/websocket: pkg.go.dev/github.com/coder/websocket, websocket.org/guides/languages/go
- Expo SDK 58 changelog: expo.dev/changelog/sdk-58; SDK 59 beta: expo.dev/changelog/sdk-59-beta
- React Native 0.89 release post: reactnative.dev/blog/2026/12/09/react-native-0.89
- react-native-maps in Expo Go (SDK 58): docs.expo.dev/versions/v58.0.0/sdk/map-view
- Render: render.com/changelog/free-web-services-now-remain-active-while-receiving-websocket-messages, render.com/docs/free, render.com/docs/websocket
- MAVLink `GLOBAL_POSITION_INT` units: mavlink-mappings `standard.d.ts` on unpkg
- ArduPilot geofencing docs (ardupilot.org/copter/docs/common-geofencing-landing-page.html), PX4 geofence docs (docs.px4.io/main/en/flying/geofence.html)
- gomavlib v4: pkg.go.dev/github.com/bluenviron/gomavlib/v4

**Not verified in the sandbox:** the Go 1.27.5 toolchain could not be downloaded there, so the
geometry vectors and fake-clock claim were run on Go 1.25.1 (pure arithmetic and `synctest`, same
results). Re-run them on your 1.27.5 in Phase 1/2. Also unverified: the exact latest
`coder/websocket` tag, and whether a WebSocket *ping control frame* counts as "inbound message" for
Render's idle rule (the design uses a text message to be safe; Phase 5 tests it).

## Disclaimer (put this in the README and in the app's Settings screen)
This is a portfolio project that simulates a drone and monitors it against a made-up geofence. It
is not a flight-safety system, is not certified, has not been validated against real flights, and
must not be used to plan, authorise or monitor real aircraft operations. Follow your local aviation
authority's rules for real drones.