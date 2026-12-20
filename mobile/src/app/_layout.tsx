import { Tabs } from 'expo-router';
import { StatusBar } from 'expo-status-bar';
import { Text, type ColorValue } from 'react-native';

import { unacknowledged } from '../monitor/createMonitor';
import { useAlerts } from '../monitor/hooks';
import { useMonitorLifecycle } from '../monitor/useMonitorLifecycle';

const icon = (glyph: string) =>
  function TabIcon({ color }: { color: ColorValue }) {
    return <Text style={{ color, fontSize: 20 }}>{glyph}</Text>;
  };

export default function RootLayout() {
  useMonitorLifecycle();
  const waiting = useAlerts(unacknowledged);
  return (
    <>
      <StatusBar style="dark" />
      <Tabs screenOptions={{ tabBarActiveTintColor: '#1d4ed8' }}>
        <Tabs.Screen name="index" options={{ title: 'Monitor', tabBarIcon: icon('◎') }} />
        <Tabs.Screen
          name="alerts"
          options={{ title: 'Alerts', tabBarIcon: icon('!'), tabBarBadge: waiting || undefined }}
        />
        <Tabs.Screen name="settings" options={{ title: 'Settings', tabBarIcon: icon('≡') }} />
      </Tabs>
    </>
  );
}
