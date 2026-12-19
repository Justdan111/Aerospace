# Phase 3 (Day 3) — Expo app: resilient connection, live map, HUD, alerts

Read first: PROJECT.md "Expo Go timing risk", SPEC.md §6, §7, §4 (age of data).

## First: check the Expo date risk
Store Expo Go moves from **SDK 58 → SDK 59 in early January 2027**. Today's plan: create the app on SDK 58 and finish
the connection smoke test on a real phone *immediately*. If SDK 59 is stable by the time you start, upgrade first
(`npx expo install expo@latest && npx expo install --fix`, read the changelog), or use a development build. Record the choice.

## Goal
Phone connected to your local server (same Wi-Fi, `ws://<laptop-ip>:8080/ws`) shows the fence, a moving heading-rotated
marker, a trail, a HUD, and a banner/haptic on breach. Killing the server wifi/app backgrounding recovers cleanly.

## Checklist
### Backend leftovers (do first, about 30 min)
- [ ] Change horizontal clearance to the per-polygon formula in SPEC §3.2 (overlapping exclusions allowed). Prove nothing else moved: all §3.4/§3.5 vectors and §5.1 sequences still pass unchanged, plus a grid comparison of the old and new formulas on the demo fence (0 differences). Add an overlapping-exclusions test and the "first containing exclusion only" mutation.
- [ ] `GET /v1/fence` and `GET /v1/state` (SPEC §9), with tests. They're useful for curl debugging while you build the app.

### Setup
- [ ] `npx create-expo-app@latest mobile --template` (default TypeScript, Expo Router); Node 22.13+/24.3+/26+ (not odd versions). Strict TS.
- [ ] `npx expo install react-native-maps expo-haptics @react-native-community/netinfo @react-native-async-storage/async-storage expo-keep-awake`.
- [ ] Settings screen: server URL (persisted), disclaimer text (PROJECT.md), version info.
- [ ] Do **not** use `expo-maps` (needs a dev build) or Google-key-only features (Android standalone would require a billing account).

### Protocol layer (`src/protocol`)
- [ ] TypeScript types + `parseMessage(unknown)` with runtime validation (hand-written is fine; reject unknown/bad shapes, never crash).
- [ ] Tests parse the **same golden fixtures** as the Go side. Unknown `type` ignored; `v` > 1 ignored.

### ConnectionManager (`src/connection`, plain TS, no React)
- [ ] State machine: `idle → connecting → live → stale → reconnecting → offline`.
- [ ] App-level `ping` every 5 s; timeouts per SPEC §4 (3 s no telemetry → NO DATA, 15 s silence → replace socket, 10 s no hello → back off) (RN's `WebSocket` exposes no pong events, so protocol ping is invisible — hence app-level).
- [ ] Close codes 1001/1006/1011/4001 all mean "reconnect and resume" (SPEC §6); a 4001 may never arrive, because a write timeout shows up as 1006.
- [ ] Reconnect with exponential backoff + full jitter, cap ~15 s, reset on a successful `hello`. Unit-test the backoff with fake timers.
- [ ] After `hello`: send `resume {instance_id, last_alert_seq}`; handle instance change.
- [ ] `AppState` `active` → reconnect immediately; `background` → close cleanly. NetInfo regained → reconnect now.
- [ ] Never keep two sockets: a connection generation counter so a late `onclose` from an old socket can't clobber the new one (test it).

### State and UI
- [ ] Hot store for telemetry (`useSyncExternalStore`, selectors) separate from cold alert store; verify the map doesn't re-render the whole tree at 5 Hz (React Profiler or a render-count test).
- [ ] Map: `Polygon` for inclusion, `Polygon`s for exclusions, `Marker` rotated by heading (hide arrow if heading null), `Polyline` trail capped ~60 points, auto-fit to fence on first connect.
- [ ] Colour **and** icon/label by state (INSIDE/WARNING/BREACH/UNKNOWN) — never colour alone.
- [ ] HUD: rel-alt, ground speed, heading, fix/sats, clearance, **data age** (own monotonic clock), connection state.
- [ ] Alert banner + `expo-haptics` on BREACH and UNKNOWN; alerts tab with list, local acknowledge, "previous session" marking, "some alerts missed" for `gap`.
- [ ] Optional: `expo-keep-awake` while monitoring.

### Checks
- [ ] Run each SPEC §10 scenario via curl and watch the app match the expected transitions.
- [ ] Airplane-mode toggle, background/foreground, kill+restart server: all recover; connection banner tells the truth each time.
- [ ] `npx tsc --noEmit`, lint, unit tests green.

## What "done" looks like
A short screen recording on a real phone: east_breach turns the marker red with haptic + alert; airplane mode shows "offline", not "inside"; restoring it resumes and lists the missed alert.

## Explicitly NOT today
Auth, push notifications, multiple drones, offline maps, deploy, animations beyond what clarifies state.

## Traps
- Showing the last-known state as if live when the link is dead (the central lie this project exists to avoid).
- Computing data age from `server_time` vs the phone clock.
- Re-rendering the map at 5 Hz through a Context provider.
- Stale `onclose` from a previous socket triggering a second reconnect loop.
- Starting on SDK 58 after the Expo Go flip and being unable to open the project.