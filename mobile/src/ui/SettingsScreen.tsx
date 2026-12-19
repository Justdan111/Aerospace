import Constants from 'expo-constants';
import { useState } from 'react';
import { ScrollView, StyleSheet, Text, TextInput, View } from 'react-native';

import { useSession } from '../monitor/hooks';
import { defaultServerUrl, monitor } from '../monitor/instance';
import { saveUrl } from '../monitor/savedUrl';
import { parseServerUrl } from '../monitor/serverUrl';
import { Button } from './Button';

export function SettingsScreen() {
  const url = useSession((s) => s.url);
  const instanceId = useSession((s) => s.instanceId);
  const fence = useSession((s) => s.fence);
  // null until the user types, so that the field follows the address in use.
  const [typed, setTyped] = useState<string | null>(null);
  const [note, setNote] = useState('');

  const change = (next: string, saved: string | null) => {
    monitor.start(next);
    setTyped(null);
    setNote('Saved.');
    saveUrl(saved).catch(() => setNote('In use now, but it could not be saved.'));
  };
  const save = () => {
    const next = parseServerUrl(typed ?? url ?? '');
    if (next) change(next, next);
    else setNote('This does not look like a server address. Example: ws://192.168.1.20:8080/ws');
  };
  const reset = () => change(defaultServerUrl(), null);

  return (
    <ScrollView style={styles.page} contentContainerStyle={styles.content} keyboardShouldPersistTaps="handled">
      <View style={styles.card}>
        <Text style={styles.title}>Server address</Text>
        <TextInput
          accessibilityLabel="Server address"
          style={styles.input}
          value={typed ?? url ?? ''}
          onChangeText={setTyped}
          onSubmitEditing={save}
          autoCapitalize="none"
          autoCorrect={false}
          keyboardType="url"
        />
        <Button title="Save and connect" onPress={save} />
        <Button quiet title="Use the default" onPress={reset} />
        {note !== '' && <Text style={styles.text}>{note}</Text>}
      </View>
      <View style={styles.card}>
        <Text style={styles.title}>Not a flight-safety system</Text>
        <Text style={styles.text}>
          This is a portfolio project that simulates a drone and monitors it against a made-up geofence. It is
          not certified, has not been validated against real flights, and must not be used to plan, authorise or
          monitor real aircraft operations. Follow your local aviation authority&apos;s rules for real drones.
        </Text>
      </View>
      <View style={styles.card}>
        <Text style={styles.title}>Version</Text>
        <Text style={styles.text}>App {Constants.expoConfig?.version ?? '?'}</Text>
        <Text style={styles.text}>Expo SDK {Constants.expoConfig?.sdkVersion ?? '?'}</Text>
        <Text style={styles.text}>Fence: {fence?.name ?? 'not received'}</Text>
        <Text style={styles.text}>Server instance: {instanceId ?? 'not connected yet'}</Text>
      </View>
    </ScrollView>
  );
}

const styles = StyleSheet.create({
  page: { backgroundColor: '#f3f4f6' },
  content: { padding: 12, gap: 12 },
  card: { gap: 10, padding: 16, borderRadius: 12, backgroundColor: '#fff' },
  title: { fontSize: 17, fontWeight: '700', color: '#111827' },
  text: { fontSize: 15, lineHeight: 21, color: '#374151' },
  input: {
    minHeight: 44,
    paddingHorizontal: 12,
    borderWidth: 1,
    borderColor: '#9ca3af',
    borderRadius: 10,
    fontSize: 16,
    color: '#111827',
  },
});
