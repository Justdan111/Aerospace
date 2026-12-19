# Day 2 planted bugs (2026-12-19)

Each bug was put into its own throwaway copy of the repo, one at a time, and the whole test suite was
run against it. 24 bugs: 23 caught, 1 not caught because it is not a bug (1b, explained below).

| # | Planted bug | From SPEC §12 | Result | Caught by (examples) |
|---|---|---|---|---|
| 1a | Ray rule: `>` to `>=` on one end of the edge | yes | caught | planar vectors, ray against winding grid |
| 1b | Ray rule: `>` to `>=` on both ends | yes | **not caught: equivalent** | see below |
| 2a | Breach at c = 0 | yes | caught | planar vectors, transition rules |
| 2b | `eps` dropped (c < 0) | yes | caught | transition rules |
| 3 | Exclusion edges ignored in the distance | yes | caught | planar and geographic vectors, scenarios |
| 4 | `vz` sign wrong | yes | caught | conversion table, sign test, simulator path |
| 5 | WARNING at c < warn instead of <= | yes | caught | east breach sequence |
| 6a | Clear counter not reset by a bad tick | yes | caught | transition rules, random walks |
| 6b | Counter carried into the next state | yes | caught | transition rules, random walks |
| 7 | BREACH clears in 1 tick | yes | caught | §5.1 sequence, scenarios |
| 8 | Invalid input keeps the previous state | yes | caught | unknown handling, watchdog, scenarios |
| 9 | Unknown heading sent as 0 | yes | caught | heading test |
| 10 | Alert dropped when the queue is full | yes | caught | queue overflow |
| 11 | Hub waits for a slow client | yes, adapted | caught | queue overflow |
| 12 | `instance_id` ignored in resume | yes | caught | resume table |
| 13 | Alerts not held back before resume | no | caught | resume order |
| 14 | Gap flag never set | no | caught | ring buffer, resume table |
| 15 | Watchdog not pushed back by frames | no | caught | scenarios, stream cadence |
| 16 | Watchdog does nothing | no | caught | `link_loss`, watchdog test |
| 17 | Clearance reported while UNKNOWN | no | caught | engine test |
| 18 | NaN clearance not treated as invalid | no | caught | transition rules |
| 19 | Exclusion checked by one vertex only | no | caught | config validation |
| 20 | Any token accepted | no | caught | scenario endpoint table |
| 21 | No rate limit on the scenario endpoint | no | caught | rate limit test |
| 22 | Only the first exclusion that contains the point (added on day 3) | yes | caught | overlapping exclusions |

## Why 1b cannot be caught
The rule must give the point where two edges meet to exactly one of them. `>` on both ends gives each
edge its lower end; `>=` on both ends gives each edge its upper end. Both are correct half-open rules.
They differ only for points exactly on an edge, and the distance check answers those before the ray is
cast. The winding-number grid test also passes with 1b in place: no disagreement on 62,653 points. The
real bug is 1a, mixing the two.

## Adapted
SPEC §12 says "hold the hub mutex while writing to a socket". The hub has no mutex: one goroutine owns
the clients. The same mistake here is letting that goroutine wait for a client, which is number 11.
