export const BACKOFF_BASE_MS = 1_000;
export const BACKOFF_CAP_MS = 15_000;

/**
 * How long to wait before reconnect number `attempt` (counted from 0).
 *
 * The ceiling doubles every time, up to the cap. The wait is a random point below it
 * ("full jitter"), so that phones cut off together do not all come back together.
 */
export function backoffDelay(attempt: number, random: () => number): number {
  return random() * Math.min(BACKOFF_CAP_MS, BACKOFF_BASE_MS * 2 ** attempt);
}
