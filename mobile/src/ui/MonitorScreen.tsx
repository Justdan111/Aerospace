import { useKeepAwake } from 'expo-keep-awake';
import { StyleSheet, Text, View } from 'react-native';

import { alertsMissed, bannerAlert } from '../monitor/createMonitor';
import { formatServerTime } from '../monitor/format';
import { useAlerts, useSession } from '../monitor/hooks';
import { monitor } from '../monitor/instance';
import { Button } from './Button';
import { FenceMap } from './FenceMap';
import { Hud, StateBar } from './Hud';
import { describe, LOOK } from './look';

/** Must not read telemetry itself: then everything below would render 5 times a second. */
export function MonitorScreen() {
  useKeepAwake();
  const fence = useSession((s) => s.fence);
  return (
    <View style={styles.screen}>
      <StateBar />
      <View style={styles.map}>
        {fence ? (
          <FenceMap fence={fence} />
        ) : (
          <Text style={styles.waiting}>The map appears when the server has sent the fence.</Text>
        )}
        {/* Always there and not closable: the fence lies over real streets. */}
        <View style={styles.badge} pointerEvents="none">
          <Text style={styles.badgeText}>SIMULATED DATA · fictional fence</Text>
        </View>
        <AlertBanner />
      </View>
      <Hud />
    </View>
  );
}

function AlertBanner() {
  const item = useAlerts(bannerAlert);
  const missed = useAlerts(alertsMissed);
  if (!item) return null;
  const look = LOOK[item.alert.to];
  return (
    <View style={[styles.banner, { borderColor: look.color }]} accessibilityLiveRegion="assertive">
      <Text style={[styles.bannerTitle, { color: look.color }]}>
        {look.icon} {describe(item.alert.to, item.alert.reasons)}
      </Text>
      <Text style={styles.bannerText}>
        Alert {item.alert.seq}, {formatServerTime(item.alert.server_time)}
        {item.origin === 'missed' && `, happened while disconnected (${missed} missed in total)`}
      </Text>
      <Button title="Acknowledge" onPress={() => monitor.acknowledgeAll()} />
    </View>
  );
}

const styles = StyleSheet.create({
  screen: { flex: 1, backgroundColor: '#fff' },
  map: { flex: 1, backgroundColor: '#e5e7eb', justifyContent: 'center' },
  badge: {
    position: 'absolute',
    right: 8,
    bottom: 8,
    paddingHorizontal: 10,
    paddingVertical: 4,
    borderRadius: 6,
    backgroundColor: 'rgba(17, 24, 39, 0.85)',
  },
  badgeText: { color: '#fff', fontSize: 12, fontWeight: '700' },
  waiting: { textAlign: 'center', padding: 32, fontSize: 16, color: '#374151' },
  banner: {
    position: 'absolute',
    top: 12,
    left: 12,
    right: 12,
    gap: 8,
    padding: 14,
    borderWidth: 3,
    borderRadius: 14,
    backgroundColor: '#fff',
  },
  bannerTitle: { fontSize: 18, fontWeight: '800' },
  bannerText: { fontSize: 14, color: '#374151' },
});
