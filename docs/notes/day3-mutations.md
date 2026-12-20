# Day 3: planted bugs in the app

Each bug was put into a copy of the app on its own, and the whole test suite was run.

| # | Bug | Result | Caught by |
|---|---|---|---|
| 1 | A stale `onclose` starts a second loop | caught | late onclose from an old socket |
| 1b | A stale `onmessage` is still read | caught | same |
| 2 | Data age from `server_time` | caught | data age runs on the clock of the phone |
| 2b | Data age from the wall clock | caught | same (the test changes the phone's time) |
| 3 | Backoff without a cap | caught | ceiling; waits up to 15 s |
| 4 | Unknown message type crashes the parser | caught | unknown types ignored; junk does no harm |
| 5 | Heading `null` drawn as north | caught | an unknown heading has no arrow |
| 5b | Heading `null` read as 0 by the parser | caught | golden fixture; same |
| 6 | Alerts not de-duplicated | caught | same alert twice |
| 6b | De-duplicated by number, ignoring the instance | caught | same number after a restart |
| 7 | 4001 treated as fatal | caught | close code 4001 |
| 8 | The whole screen renders at 5 Hz | caught | 50 messages leave the map alone |
| 9 | Last state still shown while offline | caught | INSIDE is gone from the whole screen |
| 10 | Old data on a live link still says INSIDE | caught | silence turns INSIDE into NO DATA |
| 11 | A replayed alert overwrites the current state | caught | missed alerts do not turn the state back |
| 12 | Resume always asks from 0 | caught | close codes: resume with the last number |
| 13 | The old alert number is sent to a new instance | caught | a different instance starts from 0 |
| 14 | Backoff not reset by `hello` | caught | waits reset after a hello |
| 15 | Gives up while the phone says "no network" | caught | "no network" is a hint |
| 16 | `inactive` closes the connection | caught | AppState and NetInfo |
| 17 | NetInfo `null` counts as offline | caught | same |
| 18 | Status reported for every message | caught | telemetry does not report a status |
| 19 | The marker view may be flattened | **missed** | see below |

## Number 19 was a real bug
It was not invented. The first run in the simulator drew the drone 56 points to the side while every test passed:
component tests do not draw a map. It was found by looking, and confirmed by comparing the marker on screen with
`/v1/state`. There is now a test that the setting stays in place. That test would catch the same mistake again,
but not another reason for a misplaced marker. Only a look at a device does that.

Bug 18 was also real: the first version of `ConnectionManager` did it, and re-reading the code found it.
