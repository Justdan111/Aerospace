import type { Phase } from '../connection/ConnectionManager';
import type { VehicleState } from '../protocol/messages';

/** Telemetry older than this no longer says where the drone is. It normally comes every 0.2 s. */
export const DATA_MAX_AGE_MS = 3_000;

export type Display =
  | VehicleState
  | 'NO_DATA'
  | 'PAUSED'
  | 'CONNECTING'
  | 'LINK_LOST'
  | 'RECONNECTING'
  | 'OFFLINE';

/**
 * The one thing the app says about the drone. Every part of the screen that shows the
 * state gets it from here, so there is one place to keep honest: a vehicle state comes
 * out only if the link is live AND the data is fresh.
 */
export function displayOf(phase: Phase, state: VehicleState, dataAgeMs: number | null): Display {
  switch (phase) {
    case 'idle':
      return 'PAUSED';
    case 'connecting':
      return 'CONNECTING';
    case 'stale':
      return 'LINK_LOST';
    case 'reconnecting':
      return 'RECONNECTING';
    case 'offline':
      return 'OFFLINE';
    case 'live':
      // The server says UNKNOWN precisely when telemetry stops, so its age is no objection.
      if (state === 'UNKNOWN') return state;
      return dataAgeMs === null || dataAgeMs > DATA_MAX_AGE_MS ? 'NO_DATA' : state;
  }
}
