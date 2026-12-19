import { StyleSheet, Text, View } from 'react-native';

import { useDataAge, useDisplay, useSession, useTelemetry } from '../monitor/hooks';
import { formatClearance, formatHeading } from '../monitor/format';
import { VEHICLE_STATES } from '../protocol/messages';
import { LOOK } from './look';

export function StateBar() {
  const look = LOOK[useDisplay()];
  return (
    <View
      style={[styles.bar, { backgroundColor: look.color }]}
      accessible
      accessibilityLiveRegion="assertive"
      accessibilityLabel={`${look.label}. ${look.detail}`}>
      <Text style={styles.barIcon}>{look.icon}</Text>
      <View style={styles.barText}>
        <Text style={styles.barLabel}>{look.label}</Text>
        <Text style={styles.barDetail}>{look.detail}</Text>
      </View>
    </View>
  );
}

const PHASE = {
  idle: 'paused',
  connecting: 'connecting',
  live: 'connected',
  stale: 'silent',
  reconnecting: 'reconnecting',
  offline: 'no network',
} as const;

const FIX = ['none', 'none', '2D', '3D'];

export function Hud() {
  const t = useTelemetry((s) => s.latest);
  const phase = useSession((s) => s.status.phase);
  const display = useDisplay();
  const age = useDataAge();
  const current = (VEHICLE_STATES as readonly string[]).includes(display);

  return (
    <View style={styles.hud}>
      {/* Three different meanings of "alive", kept apart (PROJECT.md, decision 5). */}
      <View style={styles.row}>
        <Value name="Server" value={PHASE[phase]} />
        <Value name="Data age" value={age} />
        <Value name="GPS" value={t ? `${FIX[t.fix] ?? '3D+'} · ${t.sats} sats` : '—'} old={!current} />
      </View>
      {/* Always there, so that the map above does not jump when it fills. */}
      <Text style={styles.old}>{t && !current ? 'Last known values, not current' : ' '}</Text>
      <View style={styles.row}>
        <Value name="Clearance" value={t ? formatClearance(t.clearance_m) : '—'} old={!current} />
        <Value name="Height" value={t ? `${t.rel_alt_m.toFixed(1)} m` : '—'} old={!current} />
        <Value name="Speed" value={t ? `${Math.hypot(t.vn_mps, t.ve_mps).toFixed(1)} m/s` : '—'} old={!current} />
        <Value name="Heading" value={t ? formatHeading(t.heading_deg) : '—'} old={!current} />
      </View>
    </View>
  );
}

function Value({ name, value, old = false }: { name: string; value: string; old?: boolean }) {
  return (
    <View style={styles.value}>
      <Text style={styles.name}>{name}</Text>
      <Text style={[styles.number, old && styles.faded]} numberOfLines={1} adjustsFontSizeToFit>
        {value}
      </Text>
    </View>
  );
}

const styles = StyleSheet.create({
  bar: { flexDirection: 'row', alignItems: 'center', gap: 14, paddingHorizontal: 18, paddingVertical: 12 },
  barIcon: { color: '#fff', fontSize: 32, fontWeight: '800', width: 34, textAlign: 'center' },
  barText: { flex: 1 },
  barLabel: { color: '#fff', fontSize: 24, fontWeight: '800', letterSpacing: 0.5 },
  barDetail: { color: '#fff', fontSize: 14 },
  hud: { backgroundColor: '#fff', paddingHorizontal: 14, paddingVertical: 10, gap: 8 },
  row: { flexDirection: 'row', gap: 10 },
  value: { flex: 1 },
  name: { color: '#4b5563', fontSize: 12 },
  number: { color: '#111827', fontSize: 17, fontWeight: '600', fontVariant: ['tabular-nums'] },
  faded: { color: '#6b7280', fontWeight: '400' },
  old: { color: '#374151', fontSize: 13, fontWeight: '600' },
});
