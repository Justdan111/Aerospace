export function formatHeading(deg: number | null): string {
  if (deg === null) return 'unknown';
  return `${String(Math.round(deg) % 360).padStart(3, '0')}°`;
}

export function formatClearance(metres: number | null): string {
  if (metres === null) return 'unknown';
  const rounded = Math.round(metres * 10) / 10 + 0; // + 0 turns -0 into 0
  return `${rounded.toFixed(1)} m`;
}

export function formatAge(ms: number | null): string {
  if (ms === null) return '—';
  const seconds = Math.floor(ms / 1000);
  if (seconds < 1) return 'under 1 s';
  if (seconds < 60) return `${seconds} s`;
  return `${Math.floor(seconds / 60)} min ${seconds % 60} s`;
}

/** For alerts. Says whose clock it is, because the phone's may differ. */
export function formatServerTime(iso: string): string {
  const t = new Date(iso);
  const clock = [t.getHours(), t.getMinutes(), t.getSeconds()].map((n) => String(n).padStart(2, '0'));
  return `at ${clock.join(':')} (server)`;
}
