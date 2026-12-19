import type { Display } from '../monitor/display';
import type { VehicleState } from '../protocol/messages';

const GREY = '#4b5563';

/** Colour, icon and words for everything the app can say. Never colour alone. */
export const LOOK: Record<Display, { color: string; icon: string; label: string; detail: string }> = {
  INSIDE: { color: '#15803d', icon: '✓', label: 'INSIDE', detail: 'Within all limits' },
  WARNING: { color: '#b45309', icon: '!', label: 'WARNING', detail: 'Close to a limit' },
  BREACH: { color: '#b91c1c', icon: '✕', label: 'BREACH', detail: 'A limit is broken' },
  UNKNOWN: { color: '#6d28d9', icon: '?', label: 'UNKNOWN', detail: 'No trustworthy position from the drone' },
  NO_DATA: { color: GREY, icon: '–', label: 'NO DATA', detail: 'Connected, but no recent telemetry' },
  PAUSED: { color: GREY, icon: '–', label: 'PAUSED', detail: 'Not monitoring' },
  CONNECTING: { color: GREY, icon: '–', label: 'CONNECTING', detail: 'State not known yet' },
  LINK_LOST: { color: GREY, icon: '–', label: 'LINK LOST', detail: 'The server has gone quiet. State not known' },
  RECONNECTING: { color: GREY, icon: '–', label: 'RECONNECTING', detail: 'Not connected. State not known' },
  OFFLINE: { color: GREY, icon: '–', label: 'OFFLINE', detail: 'This phone has no network. State not known' },
};

const REASONS: Record<string, string> = {
  OUTSIDE_INCLUSION: 'outside the allowed area',
  INSIDE_EXCLUSION: 'inside a no-fly zone',
  ALT_MAX: 'above the ceiling',
  ALT_MIN: 'below the floor',
};

export function describe(to: VehicleState, reasons: string[]): string {
  if (to === 'UNKNOWN') return 'UNKNOWN: position lost';
  if (reasons.length === 0) return to;
  return `${to}: ${reasons.map((r) => REASONS[r] ?? r).join(', ')}`;
}
