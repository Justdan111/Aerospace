import type { Phase } from '../connection/ConnectionManager';
import { VEHICLE_STATES } from '../protocol/messages';
import { displayOf } from './display';

test.each(VEHICLE_STATES)('live with fresh data shows %s', (state) => {
  expect(displayOf('live', state, 100)).toBe(state);
});

test.each<[Phase, string]>([
  ['idle', 'PAUSED'],
  ['connecting', 'CONNECTING'],
  ['stale', 'LINK_LOST'],
  ['reconnecting', 'RECONNECTING'],
  ['offline', 'OFFLINE'],
])('%s never shows a vehicle state, whatever came last', (phase, want) => {
  for (const state of VEHICLE_STATES) expect(displayOf(phase, state, 0)).toBe(want);
});

test('a live connection with old data is NO_DATA, not INSIDE', () => {
  expect(displayOf('live', 'INSIDE', 3_000)).toBe('INSIDE');
  expect(displayOf('live', 'INSIDE', 3_001)).toBe('NO_DATA');
  expect(displayOf('live', 'INSIDE', null)).toBe('NO_DATA');
});

test('UNKNOWN from the server stays UNKNOWN however old the telemetry is', () => {
  expect(displayOf('live', 'UNKNOWN', 60_000)).toBe('UNKNOWN');
});
