import { FlatList, StyleSheet, Text, View } from 'react-native';

import { needsAck, unacknowledged, type AlertItem } from '../monitor/createMonitor';
import { formatClearance, formatServerTime } from '../monitor/format';
import { useAlerts, useSession } from '../monitor/hooks';
import { monitor } from '../monitor/instance';
import { Button } from './Button';
import { describe, LOOK } from './look';

export function AlertsScreen() {
  const items = useAlerts((all) => all);
  const instanceId = useSession((s) => s.instanceId);
  const restarted = useSession((s) => s.restarted);
  return (
    <FlatList
      style={styles.list}
      contentContainerStyle={styles.content}
      data={items}
      keyExtractor={(item) => item.key}
      renderItem={({ item }) => <Row item={item} previous={item.instanceId !== instanceId} />}
      ListEmptyComponent={<Text style={styles.small}>No alerts yet.</Text>}
      ListHeaderComponent={
        <View style={styles.header}>
          {restarted && (
            <View style={styles.notice}>
              <Text style={styles.noticeText}>Server restarted. Its alert numbers started again from 1.</Text>
              <Button quiet title="OK" onPress={() => monitor.dismissRestarted()} />
            </View>
          )}
          {unacknowledged(items) > 0 && (
            <Button title="Acknowledge all" onPress={() => monitor.acknowledgeAll()} />
          )}
        </View>
      }
    />
  );
}

const ORIGIN = {
  live: '',
  missed: 'happened while disconnected',
  history: 'from before the app was opened',
} as const;

function Row({ item, previous }: { item: AlertItem; previous: boolean }) {
  const { alert, origin } = item;
  const look = LOOK[alert.to];
  const notes = [
    formatServerTime(alert.server_time),
    ORIGIN[origin],
    previous && 'previous session',
    needsAck(item) && 'not acknowledged',
  ].filter(Boolean);
  return (
    <View>
      <View style={[styles.row, { borderLeftColor: look.color }]}>
        <Text style={[styles.icon, { color: look.color }]}>{look.icon}</Text>
        <View style={styles.text}>
          <Text style={styles.title}>{describe(alert.to, alert.reasons)}</Text>
          <Text style={styles.small}>
            #{alert.seq}, was {alert.from}, clearance {formatClearance(alert.clearance_m)}
          </Text>
          <Text style={styles.small}>{notes.join(' · ')}</Text>
        </View>
        {needsAck(item) && <Button quiet title="Ack" onPress={() => monitor.acknowledge(item.key)} />}
      </View>
      {/* The list is newest first, so what came before this alert belongs below it. */}
      {alert.gap && <Text style={styles.gap}>Some alerts missed here: the server no longer has them.</Text>}
    </View>
  );
}

const styles = StyleSheet.create({
  list: { backgroundColor: '#f3f4f6' },
  content: { padding: 12, gap: 10 },
  header: { gap: 10 },
  notice: { padding: 12, gap: 8, borderRadius: 10, backgroundColor: '#fef3c7' },
  noticeText: { fontSize: 15, color: '#111827' },
  row: {
    flexDirection: 'row',
    alignItems: 'center',
    gap: 12,
    padding: 12,
    borderLeftWidth: 6,
    borderRadius: 10,
    backgroundColor: '#fff',
  },
  icon: { fontSize: 24, fontWeight: '800', width: 24, textAlign: 'center' },
  text: { flex: 1, gap: 2 },
  title: { fontSize: 16, fontWeight: '700', color: '#111827' },
  small: { fontSize: 13, color: '#4b5563' },
  gap: { padding: 10, fontSize: 14, fontWeight: '600', color: '#92400e' },
});
