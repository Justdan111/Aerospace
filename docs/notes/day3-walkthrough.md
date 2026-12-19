# Day 3 walkthrough: the parts that are not obvious

Everything in `src/protocol`, `src/connection` and `src/monitor/createMonitor.ts` is plain TypeScript. React
only reads from it.

## 1. `useSyncExternalStore` (`src/store/createStore.ts`)
A store is a value, a way to replace it, and a set of listeners. `set` never changes the old value in place:
React finds out whether something changed by comparing the old and the new one with `Object.is`.

```ts
useSyncExternalStore(store.subscribe, () => select(store.get()))
```
- First argument: how to be told that *something* changed. React calls it once and keeps the unsubscribe.
- Second argument: how to read *my* part. React calls it after every change and renders only if the answer
  is different from last time.

So 5 telemetry messages a second wake every reader of the telemetry store, but a component that reads only
`trail` renders once a second, and the map, which reads only `fence`, not at all.

**Why not Context?** A changed context value re-renders every component that uses that context; there is no
"only my part".

**The trap:** `select` must not build a new object. `(t) => ({ lat: t.lat })` is different every time, so
React renders, asks again, gets another new object, and loops. Return a plain value, or something that is
already in the store. `bannerAlert` does the second: it returns an item from the list.

**Values that depend on time.** The age of the data goes up while nothing arrives, so nothing would wake the
component. A third store, `clock`, ticks twice a second. `useDisplay` and `useDataAge` listen to all three and
return *text*. Most ticks give the same text, so most ticks render nothing. They read the time from the
`clock` store and never call `performance.now()` themselves: a value that is different at every read is the
same endless loop.

## 2. One connection at a time (`src/connection/ConnectionManager.ts`)

```ts
private connect() {
  this.drop();                            // 1
  const generation = this.generation;     // 2
  ...
  socket.onclose = (event) => {
    if (generation === this.generation) this.closed(event.code ?? 1006);   // 3
  };
```
1. `drop` lets go of the old socket and every timer, and adds 1 to `this.generation`.
2. `generation` is a local constant. Each handler below keeps the number from when it was made.
3. The old socket's `onclose` can arrive seconds later. It still has the old number, so it does nothing.

Without line 3: the app comes to the front and opens socket B; then the late `onclose` of socket A arrives,
is taken for B's, and starts a reconnect. B is thrown away, *its* `onclose` comes late too, and so on. That
is planted bug 1.

**Why ping if the server already sends a heartbeat?** Silence is judged by what comes in, and the heartbeat
covers that. The ping is for the other direction: it keeps a free Render server awake (SPEC §9). The answer,
`pong`, counts as a sign of life like any other message. React Native does not show protocol-level pongs.

**From silence to a new socket:** 3 s without telemetry: the state is hidden (`NO DATA`). 12 s without any
message: `stale`. 15 s: the socket is replaced. Waiting for `onclose` would not work, because a dead Wi-Fi
connection does not close, it only goes quiet.

**The hello timeout (10 s).** An attempt to reach an address that does not answer can hang for a minute or
more. "Connected" also does not mean much until `hello` has arrived, so only `hello` resets the backoff.

**Full jitter.** The wait is a random point between 0 and the ceiling (1, 2, 4, 8, 15, 15... s). After a server
restart, a hundred phones spread out instead of all knocking in the same instant.

## 3. AppState and NetInfo (`src/monitor/useMonitorLifecycle.ts`)
- **`inactive` is ignored.** iOS reports it when Control Center covers the app. Anyone turning on airplane
  mode goes through it, and closing the connection there would show "paused" instead of "offline".
- **`background` closes the socket.** iOS stops JavaScript soon after, so timers would freeze halfway and the
  server would be talking to nobody.
- **The age is forgotten in the background.** `performance.now()` may stand still while the phone sleeps. After
  an hour asleep, data could look 5 seconds old. Instead it has no age, which counts as not fresh.
- **Both events can come together.** Back from the background with the network just regained, both ask for a
  connection. Every path goes through `connect()`, which starts with `drop()`, so there is still one socket.
- **NetInfo is a hint, not a gate.** "No network" shows `OFFLINE` at once, but attempts go on. A phone can say it
  has no network and still reach a laptop on its own hotspot. If an attempt succeeds, it proves the hint wrong.
- **`isInternetReachable` is not used.** A server on the same Wi-Fi needs no internet.
- **`null` means "not known yet".** Reading it as "no" would show `OFFLINE` at every start.

## 4. One place decides what the screen claims (`src/monitor/display.ts`)
`displayOf` returns a vehicle state only if the link is live **and** the data is fresh. The bar, the marker and
the greyed-out numbers all use it. No component reads `telemetry.state` directly, so none can show an old one.

`UNKNOWN` is the exception to the freshness rule. The server sends it *because* telemetry stopped, so old
telemetry agrees with it.

## 5. Old alerts must not change the present (`createMonitor.ts`, `addAlert`)
After a reconnect, `hello` says the drone is `INSIDE` now. Then the replay delivers "WARNING to BREACH" from a
minute ago. Using that as the current state would show a breach that is over. Alerts up to
`hello.latest_alert_seq` are therefore listed, but do not touch the state. Missed ones buzz once in total, not
once each.

## 6. The marker (`src/ui/FenceMap.tsx`)
- `Marker` has a `rotation` prop, but not for Apple Maps. The arrow inside is rotated instead, and the map
  itself cannot be rotated, so that up is always north.
- `collapsable={false}` is needed. React Native removes views that only do layout. The map then centred the
  wrong view, and the drone was drawn 56 points too far to the side: outside the fence, with the label INSIDE.
