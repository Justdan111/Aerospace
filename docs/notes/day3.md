# Day 3 notes

## Expo
SDK 58. On 2026-12-19 the App Store had Expo Go 58.0.9, and SDK 59 was still `next` on npm. The smoke test ran on a
real iPhone before anything else was built. The Play Store version was not checked.

## Choices
- The app sends `resume` after every `hello`, also the first, with `last_alert_seq` 0. That brings the history
  without the 1 s wait. Those alerts are marked "from before the app was opened" and do not buzz.
- `stale` lasts 3 s (from 12 s to 15 s of silence), then the socket is replaced. The spec did not say.
- An attempt is given up if `hello` does not arrive in 10 s. The spec did not say.
- The state is hidden when telemetry is older than 3 s, long before the 12 s of `stale`.
- 1008 and 1009 reconnect too; they are only logged as well.
- The trail gets one point a second, so 60 points are a minute. It starts again after a reconnect, because a line
  across the gap would show a path nobody saw.
- Only BREACH and UNKNOWN alerts ask to be acknowledged.

## Checked in the iOS simulator
- `east_breach`: red bar, marker and banner, then INSIDE again.
- Server frozen with `kill -STOP`, so that the socket stayed open but silent: NO DATA after 5 s, LINK LOST after
  14 s, RECONNECTING after 20 s, never INSIDE. After `kill -CONT` it resumed and listed the missed alert.
- App in the background during the breach: the breach was listed as "happened while disconnected".

Not possible in the simulator: haptics and airplane mode. Those need the phone.

## Open
- An alert carries no time of day, only `t_boot_ms`. For a missed alert the app can show when it was *received*, not
  when it happened.
- Going from Wi-Fi to mobile data without a moment of "no network" is only noticed through silence (up to 15 s).
- `npm audit` reports 22 moderate findings, through `minimatch` in Expo's own build tools and Jest. The offered fix
  would install Expo 52, so it was not applied.
- The fence is invented, but its coordinates are on real streets, and the map shows them.
