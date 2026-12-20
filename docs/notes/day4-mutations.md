# Day 4: planted bugs, round 2

Each bug was put into a copy of the project on its own, and all tests were run.

## New ones in the server
| # | Bug | Result | Caught by (first one) |
|---|---|---|---|
| 1 | One lock shared by all clients, held during a socket write | caught | `TestNoAlertIsLostInABurst` hangs until the test timeout |
| 2 | Alert queue as good as unbounded | caught | `TestAlertQueueOverflowDropsTheClientNotTheAlert` |
| 3 | No size limit on client messages | caught | `TestAbuseTable` |
| 3b | Size limit left at the library default (32 KB) | caught | `TestAbuseTable` |
| 4 | No body limit on the scenario endpoint | caught | `TestScenarioEndpoint` |
| 5 | `v: 2` accepted | caught | `TestAbuseTable` |
| 6 | No limit on messages per second | caught | `TestMessageFloodIsClosedWith1008` |
| 7 | WebSocket pings not counted in that limit | caught | `TestMessageFloodIsClosedWith1008` |
| 8 | Server never asks for an answer (no pings) | caught | `TestSilentClientIsDroppedWhateverTheBuffersHold` |
| 9 | Old frames are used | caught | `TestOldAndRepeatedFramesAreDropped` |
| 10 | Repeated frames are used | caught | `TestOldAndRepeatedFramesAreDropped` |
| 11 | Old frames count as a sign of life | caught | `TestVehicleRebootIsUnknownAndThenRecovers` |
| 12 | A restarted vehicle is ignored for ever | caught | `TestVehicleRebootIsUnknownAndThenRecovers` |
| 13 | Impossible jumps are believed | caught | `TestBadFramesAreNeverInside` |
| 14 | After a jump, the old place stays the reference | **missed**, then caught | `TestJumpThatStaysIsBelievedAfterThreeMoreFrames` |
| 15 | Jump check uses only the present speed | caught | `TestWhatCountsAsAJump` |
| 16 | Jump check ignores altitude | caught | `TestWhatCountsAsAJump` |
| 17 | `resume` from the future is believed | caught | `TestResumeFromTheFutureStillGetsNewAlerts` |
| 18 | Dropped telemetry not counted | caught | `TestHealthzCountsReplacedTelemetry` |
| 19 | No `ReadTimeout` | caught | `TestSlowClientsAreCutOff` |
| 20 | No `WriteTimeout` | caught | `TestClientThatDoesNotReadItsAnswerIsCutOff` |
| 21 | No `ReadHeaderTimeout` | caught | `TestSlowClientsAreCutOff` |
| 22 | No `MaxHeaderBytes` | caught | `TestHugeHeadersAreRefused` |
| 23 | Fix type 266 accepted | caught | `FuzzValidate` |
| 24 | Any browser origin accepted | caught | `TestOriginCheck` |
| 25 | Connection limit off by one | caught | `TestClientLimit` |
| 26 | Ping goroutine outlives its client | caught | `TestMessageFloodIsClosedWith1008` |
| 27 | Crossing polygon edges not checked | caught | `FuzzPolygon` |
| 28 | Message limit without a lock (a real bug of this phase) | caught | the race detector |

**14 was missed.** The tests had a single wrong position, but no vehicle that really is at the new place. Without
the reference moving along, it would have stayed UNKNOWN for a long time. There is a test for it now.

3, 3b, 6, 7 and 8 were first caught only because a test hung. The tests now give up after a minute of simulated time and
name the problem. 1 still hangs: a goroutine that waits for a lock stops the simulated clock.

28 needs the race detector, which `make check` uses. A plain `go test` was not tried.

## Earlier ones again
- **Server: 25 of 26 caught.** The one missed is 1b, `>=` at both ends of the ray rule. SPEC §12 says that it is an
  equally valid rule and not a bug.
- **App: 26 of 26 caught:** the 23 of day 3 and three new ones (badge missing, restart not reported, time of an alert
  not checked). On day 3, number 19 was missed.
