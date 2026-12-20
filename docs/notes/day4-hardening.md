# Day 4: trying to break it (2026-12-19)

All numbers were measured on one machine: an 8-core Mac, server and clients on the same computer over loopback.
A real network adds delay and loss, and its buffers have other sizes.

## Three things to explain in an interview
1. **A write that succeeds proves nothing.** It only means the kernel took the bytes. A client that had stopped
   reading kept its place for 5 to 7 minutes, although every write has a 5 s timeout. The fix is to ask the client for
   an answer, not to change a buffer or a timeout.
2. **Bad data becomes "I don't know", never "inside".** Old frames, impossible jumps and broken numbers all lead to
   UNKNOWN. It is the only answer that is wrong in neither direction.
3. **The limiter had a race that the tests did not see.** A review found it after the race detector had passed. The
   detector only sees what a test makes happen, so the fix began with a test that makes it happen.

## Clients that never read
Three normal clients and two that connect and never read. The time is from connecting until the server lets go.

| Receive buffer of the stuck client | Day 3 server | Now |
|---|---|---|
| system default | 410 s | 25.0 s |
| 4 KB | 313 s | 25.0 s |

Before, the server had to fill the buffers on both sides first, at a few kilobytes per second. Now it sends a WebSocket
ping every 10 s and waits 10 s for the answer. The last 5 s are the library waiting for the client's close frame. The
buffers no longer matter. A client that stops reading in the middle is dropped 15 to 25 s later, depending on when the
next ping is due; that range is worked out from the timers, not measured.

The other clients did not notice, before or after: all messages arrived, median 200 ms, 99th percentile 203 to 204 ms.

The client should see close code 4001, but a stuck client may not: it first finds old pings, tries to answer them, and
fails because the connection is gone. The app treats every close the same way, so nothing depends on it.

## Load test
`cmd/loadtest`, 60 s each, server with `MAX_CLIENTS` set to the number of clients, 5 messages per second each.

| Clients | Time between messages: median | p99 | max | Replaced by a newer one | CPU (of one core) | Memory, highest |
|---|---|---|---|---|---|---|
| 50 (the default limit) | 200.0 ms | 208.4 ms | 239.7 ms | 0 | 1.4% | 18 MB |
| 1,000 | 200.0 ms | 223.4 ms | 251.7 ms | 0 | 15.4% | 88 MB |
| 2,500 | 200.0 ms | 242.9 ms | 309.5 ms | 0 | 31.4% | 197 MB |
| 5,000 | 199.7 ms | 272.6 ms | 330.7 ms | 0 | 57.2% | 372 MB |
| 10,000 (the highest limit allowed) | 199.5 ms | 364.1 ms | 523.7 ms | 699 of about 2.95 million | 121.7% | 727 MB |

The rate holds everywhere. What gets worse is the spread: at 10,000 clients one message in a hundred comes more than
160 ms late, and the first messages are replaced before they can be sent. The load generator ran on the same 8 cores,
so part of that is its own doing. The default limit of 50 is far from any of this.

## Attacks
| Attack | What happens | Changed today? |
|---|---|---|
| Not JSON, half a message, two in one, 4,000 nested brackets, a null byte | `error: bad_message`, stays connected | no |
| Unknown type, the server's own types, no version, `v` 2 or -1 | `error: unsupported`, stays connected | no |
| `v` as text or 1.5; `last_alert_seq` -1, `NaN`, `"NaN"`, 1e400, 2^64 | `error: bad_message` | no |
| `last_alert_seq` of 1,000,000 when there are 3 alerts | treated as "up to date"; alert 4 arrives | **fixed**: a later `resume` could deliver alert 4 twice (the app would have ignored the second one) |
| `resume` sent nine times in a row | 200 alerts replayed once | no |
| 4,096 bytes / 4,097 bytes / 1 MB | error / closed with 1009 / 1009 | no |
| More than 10 messages per second | closed with 1008 | **new** |
| Flood of WebSocket pings | closed with 1008 | **new**: the library answers these by itself, so a limit on messages alone misses them |
| Flood while the server is closing the connection | closed | **fixed**: a race that could have crashed the whole server, see above |
| More connections than allowed | 503 | no |
| Browser page from another origin | 403 | no |
| Headers sent one byte at a time | cut off after 5 s | no |
| Body sent one byte at a time | cut off after 10.5 s | **fixed**: was still connected after 2 minutes |
| Client does not read its HTTP answer | cut off after 10 s | **fixed** |
| 100 KB of headers | 431 | **fixed**: Go allows 1 MB by default |
| Scenario endpoint: no token, wrong token, token not configured, large body, too often | 401, 401, 404, 413, 429 | no |
| Scenario endpoint: ten kinds of broken body | 400 | no |

In every case the next client was served as usual.

## Bad data
| Data | Result |
|---|---|
| NaN or infinity in any field, lat 91, lon 181, altitude -10000 or 1e9, no fix, fix -1, heading 400, 500 m/s | UNKNOWN at once |
| `hdg` 40000 on the wire | refused, and the frame that comes with the error is untrusted |
| Position 0,0 | UNKNOWN. If it stays there it is believed, and that is a BREACH |
| Older or repeated `t_boot_ms` | dropped, and does not count as a sign of life |
| Vehicle restarts, so its clock is back at zero | UNKNOWN after 1.5 s, INSIDE again 3 frames later |
| A jump further than 3 × speed × time + 10 m | UNKNOWN. Believed after 3 frames that agree |
| No frames for 1.4 s / 1.6 s | INSIDE / UNKNOWN |

The 10 m are for GPS error. The spec's rule without them would call a hovering drone's noise a jump, because its speed is
zero. So a wrong position less than 10 m away is not noticed.

**This changes what you see:** switching scenarios moves the drone to a new starting point. The engine does not know it
is a simulator and calls that a jump. The app may show UNKNOWN, and buzz, for a moment after a switch.

My own `jitter_hover` scenario broke the new rule: it jumped 78 m in one tick. It now flies to the fence first.

## Fuzzing
60 seconds each:

| Target | Inputs | Found |
|---|---|---|
| `FuzzValidate`: any numbers in a frame | 13.6 million | 1 (below), none after the fix |
| `FuzzFromWire`: any integers on the wire | 8.7 million | nothing |
| `FuzzClientMessage`: any bytes from a client | 1.2 million | nothing |
| `FuzzPolygon`: any corners | 5.3 million | nothing |
| `FuzzStarIsRefused`: polygons that always cross themselves | 5.3 million | nothing |

`FuzzValidate` found that a fix type of 266 was accepted although it does not fit the message format. It cannot
come from a real autopilot, where the field is one byte. The input is kept in `testdata/fuzz` and runs with the normal
tests.

For polygons there is a second opinion in the test: whether edges cross, worked out in whole numbers without tolerances.
Everything that crosses must have been refused.

## Killing the server under the app
`npm run chaos` runs the app's real connection code against a real server process, in about 20 seconds:
- the connection is cut 8 times while alerts are on their way: none is lost, none is listed twice;
- the server is killed 4 times in the middle of a flight, twice with `kill -9` and twice cleanly, and started again: the
  app never shows a vehicle state while the server is gone, reports the restart, and keeps the old alerts once.

The first version of this test was unreliable: it failed 2 of 5 runs. It ignored "too many requests" from the scenario
endpoint, and it counted alerts while more were arriving. After the repair it passed 5 of 5.

Watched in the iOS simulator, with a breach on the screen: RECONNECTING one second after `kill -9`, still so 7 s later,
BREACH again after the restart, "Server restarted" on the Alerts tab, every alert once, the old ones marked "previous
session". The same after a clean stop. The notice is only on the Alerts tab, not on the map.

## Known limits
- There is no limit per address: one computer can take all 50 places.
- A proxy in front of the server may answer pings itself and so hide a stuck client. To be checked in Phase 5.
- Old frames are dropped without being counted or logged.
- `time between messages` was measured on loopback only.

## For the spec
- §8: a stuck client is dropped within about 25 s, through pings; the 5 s write timeout is not what does it.
- §8: the limit of 10 messages per second should say that WebSocket pings count and that 10 at once are allowed.
- §9: `/healthz` now has `dropped_telemetry`; `ReadTimeout`, `WriteTimeout` and `MaxHeaderBytes` are set.
- §5: no rule yet for old frames, a restarted vehicle clock, or jumps. Proposed: the table above.
- PHASE4 says "jump > speed × dt × 3". A hovering drone needs the extra 10 m.
