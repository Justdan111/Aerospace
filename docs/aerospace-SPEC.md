# SPEC — Geofence Breach & Telemetry Monitor

_2026-12-19. Every number in §3–§5 below was produced by running a prototype (Go 1.25.1, pure
arithmetic). Re-run these as your **first tests** on Go 1.27.5. If your implementation disagrees
with a vector here, assume your code is wrong first, then check the vector by hand, and record
which one was at fault. (Lesson from the NEWS2 table: a spec that was never run is a rumour.)_

---
## 1. Telemetry model

### 1.1 Wire-shaped struct (internal, MAVLink-style integers)
Mirrors MAVLink `GLOBAL_POSITION_INT`. Used by `SimSource` output and any future `MAVLinkSource`.

| Field | Type | Unit | Notes |
|---|---|---|---|
| `TimeBootMs` | uint32 | ms | since vehicle boot, monotonic |
| `LatE7`, `LonE7` | int32 | degrees × 1e7 | |
| `AltMM` | int32 | mm | above mean sea level |
| `RelAltMM` | int32 | mm | above home / takeoff point. **Fence altitude uses this** |
| `VxCms`, `VyCms`, `VzCms` | int16 | cm/s | north, east, **down-positive** |
| `HdgCdeg` | uint16 | centidegrees 0..35999 | **65535 = unknown** |
| `FixType` | uint8 | | 0–1 no fix, 2 2D, 3 3D, 4+ better (from `GPS_RAW_INT`) |
| `Sats` | uint8 | | |

### 1.2 Domain struct (what the engine uses)
`Lat, Lon float64` degrees · `RelAltM float64` · `VNorth, VEast, VDown float64` m/s ·
`HeadingDeg *float64` (nil when unknown) · `Fix int` · `Sats int` · `TBootMs uint32`.

### 1.3 Conversion rules (table-test every one, including extremes)
- `deg = E7 / 1e7`, `m = mm / 1000`, `mps = cms / 100`, `deg = cdeg / 100`.
- `HdgCdeg == 65535` → `HeadingDeg = nil`. `HdgCdeg > 35999 && != 65535` → invalid frame.
- `vz` is **down-positive**: climbing at 2 m/s is `VzCms = -200`. Test this explicitly; it is the
  classic sign bug.
- Rounding: use `math.Round` (not truncation) when going domain→wire; round-trip
  `deg → E7 → deg` error must be ≤ 5e-8° (≈ 5 mm).

### 1.4 Frame validation (reject → treated as "no valid data", not a crash)
Lat in [−90, 90], lon in [−180, 180], not NaN/Inf, `Fix >= 3` for the position to be *trusted*
(frame is still forwarded to clients, but the engine marks `valid=false`), `RelAltM` within
[−500, 20000], speed ≤ 100 m/s. `valid=false` drives the UNKNOWN state (§5).

---
## 2. Projection (geographic → local metres)

Equirectangular around the fence bounding-box centre `(lat0, lon0)`:
```
R = 6371008.8 m
x = R * (lon - lon0) * cos(lat0) * π/180      // east
y = R * (lat - lat0) * π/180                  // north
```
Verified error vs haversine for the demo fence (600 × 450 m): **0.003 m** between fence vertices.
Error grows with extent: 1 km → 0.004 m, 5 km → 0.09 m, 20 km → 1.45 m, 50 km → 9.1 m.
**Rule:** validation rejects fences whose bounding box exceeds **20 km** in either direction
(documented limit), and any fence crossing ±180° or reaching |lat| > 85°.

---
## 3. Geofence model and the clearance metric

### 3.1 Config (`backend/internal/fence/fence.json`, embedded)
`//go:embed` patterns may not contain `.` or `..`, so the file must live inside the Go module, next to the code that embeds it. The app never reads this file; it gets the fence from `hello`.
```json
{
  "name": "demo-field",
  "inclusion": [[lat,lon], ...],          // ONE polygon, 3..70 vertices
  "exclusion": [ [[lat,lon], ...], ... ], // 0..N polygons
  "alt_max_m": 120,
  "alt_min_m": null,                      // optional; null by default
  "warn_margin_m": 40,
  "hysteresis_m": 10,
  "clear_ticks": 5,
  "unknown_clear_ticks": 3
}
```
Validation (return a list of errors, never panic): ≥3 and ≤70 vertices per polygon; no NaN; no
duplicate consecutive vertices; **no self-intersection** (O(n²) segment test is fine at ≤70);
exclusion polygons fully inside inclusion; `alt_min < alt_max`; margins ≥ 0; 20 km bound; closing
vertex implicit (do not repeat the first vertex).

### 3.2 Clearance (signed, metres, positive = allowed)
```
sd(P)      = signed distance to polygon P's boundary: +dist inside P, −dist outside P,
             0 within 1e-6 m of P's boundary
horizontal = min( sd(inclusion), min over every exclusion E of −sd(E) )
vertical   = min(alt_max − alt, alt − alt_min if set)
clearance  = min(horizontal, vertical)
reasons    = OUTSIDE_INCLUSION | INSIDE_EXCLUSION | ALT_MAX | ALT_MIN   (every one that applies)
breach iff clearance < −1e-6   (so exactly on a boundary / exactly at the ceiling is NOT a breach)
```
Each polygon contributes its own signed term and the overall value is the minimum. For
non-overlapping zones this gives the same numbers as "min distance to any edge, signed by region"
(the §3.4/§3.5 vectors are unchanged). It is also correct when exclusion zones **overlap**: a point
exactly on zone A's edge but 50 m inside zone B gets min(…, −0, −50) = −50, a breach. The older
"distance to any edge" form measured 0 there and missed it. Overlapping exclusions are therefore
**allowed**, and the tests must include an overlapping pair. `INSIDE_EXCLUSION` is reported if
any `sd(E) > eps`.

### 3.3 Point-in-polygon
Ray casting with the half-open rule `(a.Y > p.Y) != (b.Y > p.Y)` so a ray through a vertex is
counted once. **Cross-check against an independent winding-number implementation in a test over a
grid of points** (the prototype found 0 disagreements on all vectors). Points within 1e-6 m of an
edge are decided by the distance test, not by the ray.

### 3.4 Planar test vectors (computed, not guessed)
Fence in local metres: inclusion L-shape `[(0,0),(600,0),(600,250),(300,250),(300,450),(0,450)]`;
exclusion square `[(100,100),(200,100),(200,200),(100,200)]`; `alt_max = 120`, no `alt_min`;
`warn = 40`.

| Case | (x, y) | alt | clearance | state class | reasons |
|---|---|---|---|---|---|
| deep inside lower leg | (400, 50) | 50 | 50.000 | INSIDE | — |
| 20 m below top edge | (400, 230) | 50 | 20.000 | WARNING | — |
| in the notch (outside) | (450, 350) | 50 | −100.000 | BREACH | OUTSIDE_INCLUSION |
| inside exclusion square | (150, 150) | 50 | −50.000 | BREACH | INSIDE_EXCLUSION |
| on vertical edge x=300 | (300, 350) | 50 | 0.000 | WARNING | — |
| on reflex vertex | (300, 250) | 50 | 0.000 | WARNING | — |
| on horizontal edge y=250 | (450, 250) | 50 | 0.000 | WARNING | — |
| collinear ray, interior | (100, 250) | 50 | 50.000 | INSIDE | — |
| 1 m left of west edge | (−1, 100) | 50 | −1.000 | BREACH | OUTSIDE_INCLUSION |
| 50 m east of east edge | (650, 100) | 50 | −50.000 | BREACH | OUTSIDE_INCLUSION |
| notch, 50 m from both edges | (350, 300) | 50 | −50.000 | BREACH | OUTSIDE_INCLUSION |
| 0.1 m inside notch edge | (299.9, 300) | 50 | 0.100 | WARNING | — |
| polygon corner | (0, 0) | 50 | 0.000 | WARNING | — |
| ray level with top vertex | (450, 450) | 50 | −150.000 | BREACH | OUTSIDE_INCLUSION |
| ray level with reflex vertex | (−50, 250) | 50 | −50.000 | BREACH | OUTSIDE_INCLUSION |
| 1 m under ceiling | (400, 50) | 119 | 1.000 | WARNING | — |
| exactly at ceiling | (400, 50) | 120 | 0.000 | WARNING | — |
| over ceiling | (400, 50) | 121 | −1.000 | BREACH | ALT_MAX |

"State class" is what a *fresh, settled* tracker would classify from that clearance alone
(`c < −eps` BREACH; `c ≤ 40` WARNING; else INSIDE). The actual state also depends on history (§5).

### 3.5 Geographic demo fence (lat/lon at 6 dp — the real fixture)
SW corner at lat 9.0765, lon 7.3986 (a made-up field near Abuja; **not a real restricted area**).
Frame origin (bbox centre): lat 9.078523, lon 7.401332.

| Vertex | lat | lon |
|---|---|---|
| V0 | 9.076500 | 7.398600 |
| V1 | 9.076500 | 7.404064 |
| V2 | 9.078748 | 7.404064 |
| V3 | 9.078748 | 7.401332 |
| V4 | 9.080547 | 7.401332 |
| V5 | 9.080547 | 7.398600 |
| Exclusion E0 | 9.077399 | 7.399511 |
| Exclusion E1 | 9.077399 | 7.400421 |
| Exclusion E2 | 9.078299 | 7.400421 |
| Exclusion E3 | 9.078299 | 7.399511 |

Geographic vectors (tolerance ±0.2 m, because 6 dp ≈ 0.11 m in latitude and projection rounding):

| Case | lat | lon | alt | clearance | state class | reasons |
|---|---|---|---|---|---|---|
| deep inside lower leg | 9.076950 | 7.402243 | 50 | 50.04 | INSIDE | — |
| 20 m below top edge | 9.078568 | 7.402243 | 50 | 20.02 | WARNING | — |
| in the notch | 9.079648 | 7.402698 | 50 | −100.08 | BREACH | OUTSIDE_INCLUSION |
| inside exclusion | 9.077849 | 7.399966 | 50 | −49.96 | BREACH | INSIDE_EXCLUSION |
| 55 m outside east edge | 9.077399 | 7.404565 | 50 | −55.01 | BREACH | OUTSIDE_INCLUSION |
| 2 m outside east edge | 9.077399 | 7.404083 | 50 | −2.09 | BREACH | OUTSIDE_INCLUSION |
| over ceiling | 9.076950 | 7.402243 | 121 | −1.00 | BREACH | ALT_MAX |

**Important:** "exactly on the edge" is only a meaningful test in planar metres (§3.4). After
converting to 6-dp lat/lon you can't land exactly on an edge, so geographic vectors must sit ≥ 1 m
from edges. Don't write a lat/lon test that claims "on the edge".

---
## 4. Telemetry cadence and staleness
- Simulator: **5 Hz** (every 200 ms), ground speed ≈ 10 m/s (≈ 2 m per tick). Configurable.
- **Stale telemetry:** engine watchdog fires if no frame arrives for **1.5 s** (`stale_after`).
  It feeds `valid=false` into the tracker → UNKNOWN. Tests use `testing/synctest`
  (stable since Go 1.25; verified: a 300-tick, 60-simulated-second 5 Hz loop runs in ~2 ms with
  exact `time.Since == 60s`).
- **GPS fix loss:** `Fix < 3` → `valid=false` → UNKNOWN, regardless of the position fields.
- App timeouts (phone's monotonic clock): **3 s** without telemetry → hide the drone state
  ("NO DATA"); **15 s** without any message → treat the socket as dead and replace it;
  **10 s** without `hello` after connecting → abandon that attempt and back off.
- Clock rule: never subtract a server timestamp from a phone clock. The app measures *age of data*
  as "time since I last received a telemetry message" on its own monotonic clock.

---
## 5. State machine

States: `UNKNOWN` (initial), `INSIDE`, `WARNING`, `BREACH`. Parameters: `warn=40`, `hyst=10`,
`clear_ticks=5`, `unknown_clear_ticks=3` (all from config).

```
Step(valid, clearance):
  if !valid:               → UNKNOWN (reset counters)       [alert on transition]
  UNKNOWN:                 need `unknown_clear_ticks` consecutive valid ticks, then classify(c)
                           (may go STRAIGHT to BREACH)
  classify(c):             c < −eps → BREACH ; c ≤ warn → WARNING ; else INSIDE
  INSIDE:                  c < −eps → BREACH ; c ≤ warn → WARNING
  WARNING:                 c < −eps → BREACH ; c ≥ warn + hyst → INSIDE     (stays WARNING in 40..50)
  BREACH:                  stays until c ≥ hyst (10 m) for `clear_ticks` (5) consecutive ticks;
                           any tick with c < hyst resets the counter; then →
                           (c ≥ warn+hyst ? INSIDE : WARNING)
```
BREACH → INSIDE directly **is allowed**, but only when it has earned it: the last `clear_ticks`
clearances were all ≥ `hyst` and the current one is ≥ `warn + hyst` (50 m). Example: a drone
leaves a small exclusion zone at speed and is 50+ m clear by the 5th tick.
Fast to alarm (one tick), slow to clear (5 ticks = 1 s at 5 Hz, and 10 m of margin).
An **alert is emitted only when the state changes**, never per tick.

### 5.1 Verified sequences (replay these as tests; positions are x at y=100, 2 m/tick)
**Out-and-back east breach** (start x=520, east to 640, then back):

| Tick | x | clearance | Transition |
|---|---|---|---|
| 2 | 524 | 70.00 | UNKNOWN → INSIDE |
| 20 | 560 | 40.00 | INSIDE → WARNING |
| 41 | 602 | −2.00 | WARNING → BREACH |
| 89 | 582 | 18.00 | BREACH → WARNING (after 5 ticks ≥ 10 m) |
| 105 | 550 | 50.00 | WARNING → INSIDE |

**Boundary hover (flapping test):** 3 priming ticks at c=80, then 16 ticks of jitter on the
east edge x = 600 + j with
`j = −1.5, 1.5, −1.0, 1.0, −1.5, 1.5, −0.5, 0.5, 1.5, −1.5, 1.2, −1.2, 0.8, −0.8, 1.5, −1.5`.
Result: **exactly 2 transitions** (tick 0 INSIDE→WARNING, tick 1 WARNING→BREACH) and then it
*stays BREACH* for the remaining 14 ticks. A naive per-tick classifier would emit about 16.

**UNKNOWN handling** (`valid, c` per tick):

| Tick | valid | c | Resulting state |
|---|---|---|---|
| 0 | false | – | UNKNOWN |
| 1–2 | true | 80 | UNKNOWN (counting) |
| 3 | true | 80 | INSIDE |
| 4 | true | 80 | INSIDE |
| 5 | false | – | UNKNOWN |
| 6–7 | true | −5 | UNKNOWN (counting) |
| 8 | true | −5 | **BREACH** (re-classify, no INSIDE detour) |
| 9 | true | −5 | BREACH |

### 5.2 Alert object
```json
{"type":"alert","v":1,"seq":17,"drone_id":"sim-1","from":"WARNING","to":"BREACH",
 "reasons":["OUTSIDE_INCLUSION"],"clearance_m":-2.0,"lat":9.0774,"lon":7.4041,
 "rel_alt_m":50.0,"t_boot_ms":201500,"server_time":"2026-12-19T14:03:07.412Z"}
```
`server_time` (RFC 3339, UTC, set when the transition happens) is **for display only**: "BREACH at
14:03:07 (server time)", above all for alerts replayed after a disconnect. It is never subtracted from
the phone's clock; data age still comes from the phone's own monotonic clock (§4).
`seq` is a server-wide, strictly increasing integer from 1. It resets only if the server restarts —
which is why clients also compare `instance_id` (§7).

### 5.3 Frame-sequence rules (added after Phase 4; numbers from `docs/notes/day4-hardening.md`)
- **Old or duplicate frames** (`t_boot_ms` ≤ the last accepted one, by any amount): dropped
  silently. They don't count as invalid, don't move the state machine, and **don't feed the stale
  watchdog**, so a stream of only old frames ends in UNKNOWN after 1.5 s. (Not counted or logged:
  known limit.)
- **Vehicle clock restart** (`t_boot_ms` back near zero): every frame looks old, so all are dropped
  and the 1.5 s watchdog fires → UNKNOWN. The watchdog also forgets the last `t_boot_ms` and the
  jump reference, so the next frame is a fresh start; INSIDE again after `unknown_clear_ticks` (3)
  valid frames. Measured: UNKNOWN after 1.5 s, INSIDE 3 frames later.
- **Impossible jump**: with `a` the last frame whose values made sense and `b` the new one,
  `d = 3-D distance(a, b)` (horizontal in the local frame of §2, plus the `rel_alt_m` change) and
  `dt = (b.t_boot_ms − a.t_boot_ms) / 1000`. The frame is a jump, and untrusted → UNKNOWN, if
  `d > 3 × max(speed(a), speed(b)) × dt + 10 m`. The higher of the two speeds is used because the
  vehicle may have braked or accelerated. Boundary vectors (200 ms apart): hovering, 9.9 m → not a
  jump, 10.1 m → jump; at 10 m/s, 15.9 m → not, 16.1 m → jump; 100 m in a 4 s gap at 10 m/s → not.
  The 10 m floor stops GPS noise on a hovering drone (speed 0) from tripping it, so **a wrong
  position closer than 10 m goes unnoticed** (accepted limitation, in the README). The jump frame
  becomes the new reference, so if the vehicle really is there it is believed: UNKNOWN for the jump
  frame, then the state machine's usual 3 valid frames, then classified (e.g. straight to BREACH).
  A jump back inside never clears a BREACH directly: it goes through UNKNOWN.
- **Simulator scenario switch** (an operator action on the server, `POST /v1/sim/scenario`): the
  simulator marks the **first frame of the new flight** with `NewTrack` (an in-memory field, never
  on the wire; `FromWire` always leaves it false, so a real autopilot can't set it). For that one
  frame the engine forgets the jump reference, so the switch is **not** reported as a data fault (no
  UNKNOWN blip, no buzz), and logs `jump reference reset: the source started a new track`. The mark
  travels in the frame stream, so it can't race with the frames the way a separate "reset" call
  from the HTTP handler could. The vehicle clock keeps counting across a switch (the drone "stays
  switched on"). The tracker is **not** reset: a switch away from a BREACH still has to clear it
  the normal way. Apart from this mark, the only thing that forgets the reference is a 1.5 s
  silence, which is already UNKNOWN. Tests: a marked 300 m move stays INSIDE with no alert; the
  same move unmarked is UNKNOWN; a jump on the frame after a marked one is still UNKNOWN; a marked
  frame with no fix is still UNKNOWN; patrol → east_breach through the real simulator and engine
  gives INSIDE → WARNING → BREACH with no UNKNOWN.

---
## 6. Protocol (v1, JSON text frames over WebSocket at `/ws`)

Every message has `"v":1` and `"type"`. Unknown `type` or higher `v` → client ignores it and logs
once; server replies `error` with `code:"unsupported"` and keeps the connection if it can.
Messages are < 4 KB. Server read limit 4 KB; larger → close 1009.

### Server → client
| type | fields | rate |
|---|---|---|
| `hello` | `instance_id`, `server_time`, `tick_hz`, `fence` (full config, lat/lon; **`null` in Phase 1**, required from Phase 2), `latest_alert_seq` (0 until alerts exist), `state` | once, first |
| `telemetry` | `drone_id`, `lat`,`lon`,`rel_alt_m`,`vn_mps`,`ve_mps`,`vd_mps`,`heading_deg` (null if unknown), `fix`,`sats`,`state`,`reasons`,`clearance_m` (**null** whenever state is UNKNOWN or there is no fence: 0 means "on the boundary"),`t_boot_ms`,`seq_tel` | up to 5 Hz, **latest-wins** |
| `alert` | see §5.2 | on transition, never dropped |
| `heartbeat` | `server_time`, `latest_alert_seq` | 1 Hz |
| `error` | `code`, `message` | rare |

### Client → server
| type | fields | when |
|---|---|---|
| `resume` | `instance_id`, `last_alert_seq` | immediately after `hello` on reconnect |
| `ping` | `client_time` | every 5 s (also the Render keep-alive, §9) |

`ping` is answered with `pong` (`client_time` echoed + `server_time`) so the client can compute RTT
on its own clock.

Close codes: 1000 normal; 1001 server restarting; 1008 policy (rate limit/bad message flood);
1009 too big; 1011 internal; **4001 slow consumer** (alert queue overflowed; sent *best effort*). If a write
times out, the library has already closed the socket, so the client sees **1006** (abnormal, no close
frame) instead. **The app treats 1001, 1006, 1011 and 4001 identically: reconnect with backoff and
resume.** Only 1008/1009 get logged as "our bug or abuse".

---
## 7. Resume, restarts and `instance_id`
- Server generates a random `instance_id` at start.
- Ring buffer: last **200** alert events in memory.
- Reconnecting client sends `resume {instance_id, last_alert_seq}`.
  - Same `instance_id`: server replays alerts with `seq > last_alert_seq`, in order, then goes live.
    The replay is handed to the client's writer as **one batch** and does not count against the
    64-alert live queue (otherwise a client that missed 65+ alerts would be disconnected on every
    resume). Live alerts that arrive during the replay are queued behind it; the client still
    de-duplicates by `(instance_id, seq)`.
  - Different `instance_id` (server restarted — routine on Render free): the server's `hello`
    already carries the new id, so the client sees the change itself. It marks old alerts as
    "previous session", shows "server restarted", and starts from the new history (the server
    replays its whole ring buffer). Never assume `seq` continuity across instances.
  - If `last_alert_seq` is older than the ring buffer: replay what exists and set
    `"gap": true` on the first replayed alert so the UI can say "some alerts missed".
- Telemetry is **not** replayed; the client just waits for the next frame.
- Acknowledging an alert is local UI state only (the server has no notion of acknowledgement).

---
## 8. Hub and backpressure
- Engine publishes encoded bytes once; each client gets a pointer to the same slice (no per-client
  marshal).
- Per client: **one latest-wins telemetry slot** (overwritten if the writer is behind) and **one
  bounded alert queue** (capacity 64). Writer goroutine drains alerts first, then telemetry.
- Writes use `context.WithTimeout(…, 5s)`. An alert queue that fills closes that client with
  **4001** (best effort); a write that times out drops the connection (client sees 1006). On a real
  network the 5 s only starts once the kernel socket buffers are full, so a stuck client takes
  *longer* than 5 s to drop. Phase 4 measures how long; don't claim "5 s" anywhere until then. The producer must never block on a client (test with a client
  that never reads).
- Limit: 50 concurrent connections (config) → 503 beyond that; per-client inbound limit 10
  messages/s → close 1008 beyond.
- Goroutine ownership: engine goroutine owns tracker state; hub goroutine owns the client set;
  per-client goroutine owns its socket writes. No shared mutable state without a mutex you can name.

- **Stuck-client detection:** the server sends a WebSocket ping every 10 s and drops a client that
  doesn't answer within 10 s. Measured on loopback in Phase 4: a client that never reads is dropped after
  **~25 s** (it was 313–410 s with the write timeout alone). Other clients stayed at 5 Hz throughout.
- WebSocket control frames (ping/pong) from a client **count towards** its 10 messages/s limit
  (a burst of 10 at once is allowed). Measured: a flood of pings is closed with 1008.
- **Known gap:** there is no per-address connection limit, so one machine can take all 50 slots.
  Behind Render's proxy the remote address is the proxy's, so a fix would have to trust
  `X-Forwarded-For` from Render only. Documented in the README; not built.

---
## 9. HTTP API
| Endpoint | Purpose |
|---|---|
| `GET /healthz` | `{"status":"ok","instance_id":…,"uptime_s":…,"clients":N}` |
| `GET /v1/fence` | the fence config (same as in `hello`) |
| `GET /v1/state` | latest telemetry + state (curl-debuggable) |
| `GET /v1/alerts?since=SEQ` | ring buffer contents |
| `POST /v1/sim/scenario` | `{"name":"east_breach","seed":42}`; requires `Authorization: Bearer $SIM_TOKEN`; rate-limited; **if `SIM_TOKEN` is unset, the endpoint returns 404** (fail closed) |
| `GET /ws` | WebSocket; origin check configurable; read-only |

All JSON bodies capped with `http.MaxBytesReader` (note: Go 1.27.4 fixed a race in
`MaxBytesReader` header handling, which is another reason to be on ≥ 1.27.5). Server timeouts:
`ReadHeaderTimeout`, `IdleTimeout` set; graceful shutdown on SIGTERM sends close 1001.

`/healthz` also reports `dropped_telemetry` (latest-wins frames overwritten for slow clients, total
since start).

**HTTP limits** (Phase 4; values from `cmd/server/main.go`, `internal/api`; measured results from
`docs/notes/day4-hardening.md`):

| Limit | Value | What a client sees when it hits it |
|---|---|---|
| `ReadHeaderTimeout` | 5 s | headers sent one byte at a time: cut off after 5 s |
| `ReadTimeout` (headers + body) | 10 s | body sent one byte at a time: cut off after 10.5 s |
| `WriteTimeout` | 10 s | a client that doesn't read its HTTP answer: cut off after 10 s |
| `IdleTimeout` | 60 s | idle keep-alive connection closed |
| `MaxHeaderBytes` | 16 KiB | 100 KB of headers → 431 (Go's default would allow 1 MB) |
| Scenario body | 1 KiB (`MaxBytesReader`) | 413 |
| Scenario rate | 1 request/s, checked **after** the token (a stranger can't use up the owner's limit) | 429 with `Retry-After: 1` |
| `SIM_TOKEN` | ≥ 16 characters, compared in constant time via SHA-256; unset → 404 | 401 for missing/wrong token |
| WebSocket message size | 4096 bytes | 4097 → close 1009 |
| WebSocket messages | 10/s per client, burst 10, pings included | close 1008 |
| Connections | `MAX_CLIENTS` (default 50, max 10,000) | 503 |
| Browser origin | own host + `ALLOWED_ORIGINS` | 403 |
| Graceful shutdown | close 1001 to every client, then up to 12 s for handlers | close 1001 |

None of the HTTP timeouts apply to an upgraded WebSocket; the ping/pong rule (§8) does.

**Render keep-alive:** the free service sleeps after 15 min without an inbound HTTP request or an
inbound WebSocket *message*. The app's `ping` text message every 5 s counts while the app is open.
Phase 5 tests whether a protocol-level ping frame also counts; do not rely on it until measured.

---
## 10. Simulator scenarios (deterministic: same seed ⇒ identical frame stream)
Scenario files live in `backend/internal/sim/scenarios/` (embedded; same `go:embed` reason as
`fence.json`). Paths may be offset by ~1 cm from the planar ideal so that lat/lon rounding never
puts a tick exactly on a threshold; planar unit tests still use the exact values.
| Name | What happens | Expected transitions |
|---|---|---|
| `patrol` | loops inside the lower leg at 10 m/s | stays INSIDE (maybe WARNING near edge if path is close — design path ≥ 60 m from all edges) |
| `east_breach` | the §5.1 out-and-back | the §5.1 table |
| `exclusion_entry` | flies through the exclusion square and out | INSIDE→WARNING→BREACH(INSIDE_EXCLUSION)→WARNING→INSIDE |
| `ceiling_breach` | climbs 1 m/s past 120 m | …WARNING→BREACH(ALT_MAX) then descends and clears |
| `gps_dropout` | `fix` drops to 1 for 3 s mid-flight | →UNKNOWN, then re-classify after 3 valid ticks |
| `link_loss` | frames stop for 4 s | stale watchdog → UNKNOWN; recovery after resume of frames |
| `jitter_hover` | the §5.1 flapping vector | exactly 2 transitions |

A scenario file lists its frames' kinematics and the **expected transition list**; the test runs the
scenario through the real engine and compares. No sleeping: use `synctest`.

---
## 11. MAVLink mapping (Phase 6, informational)
`SimSource` frames already use `GLOBAL_POSITION_INT` units. A `MAVLinkSource` (gomavlib v4) would:
read `GLOBAL_POSITION_INT` + `GPS_RAW_INT` (for `fix_type`, `satellites_visible`), map them 1:1 to
§1.1, and deliver them to the same engine. ArduPilot SITL (`sim_vehicle.py`, MAVProxy) exposes UDP
14550 for this. Not part of the five days.

---
## 12. Test discipline (carried over from earlier projects)
1. Table tests for §1.3 conversions, §3.4/§3.5 vectors, §5.1 sequences.
2. **Planted-bug mutation checks.** Suggested mutations, each must make ≥1 test fail:
   flip `>` to `>=` on ONE end of the ray rule (flipping both ends is an equally valid half-open
   rule, not a bug); drop the `eps` (breach at c=0); compare against only the nearest polygon's
   edges; use only the first exclusion that contains the point (must fail the overlap test); use `vz` with the wrong sign; classify `WARNING` at `c < warn` instead of
   `≤`; reset `clear` counter wrongly; clear BREACH in 1 tick; treat `!valid` as "keep previous
   state"; send `heading=0` for unknown; drop alerts when the queue is full; hold the hub mutex
   while writing to a socket; forget `instance_id` in resume. Report caught/missed honestly.
3. `go vet`, `gofmt -l`, `go test -race -count=1 ./...`, `govulncheck ./...`.
4. Go 1.27's `encoding/json` is backed by json/v2: **do not assert on JSON error message text** in
   tests; assert on error kinds/types or behaviour (rejected or not).
5. Golden protocol fixtures in `fixtures/protocol/` parsed by both the Go and TypeScript tests.