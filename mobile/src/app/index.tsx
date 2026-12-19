import Constants from 'expo-constants';
import { useEffect, useState } from 'react';
import { Pressable, ScrollView, StyleSheet, Text } from 'react-native';

// Smoke test only: proves that this phone, in Expo Go, can reach the Go server.
// It is replaced once that works.

// In development Expo Go downloads the app from the laptop, so hostUri holds the
// laptop's address (for example "192.168.1.20:8081"). The Go server is on port 8080
// of the same machine.
const host = Constants.expoConfig?.hostUri?.split(':')[0] ?? 'localhost';
const url = `ws://${host}:8080/ws`;

export default function SmokeTest() {
  const [attempt, setAttempt] = useState(0);
  const [status, setStatus] = useState('connecting…');
  const [hello, setHello] = useState('');
  const [telemetry, setTelemetry] = useState(0);

  useEffect(() => {
    const ws = new WebSocket(url);
    ws.onopen = () => setStatus('CONNECTED');
    ws.onmessage = (event) => {
      const message = JSON.parse(String(event.data));
      if (message.type === 'hello') setHello(JSON.stringify(message, null, 2));
      if (message.type === 'telemetry') setTelemetry((n) => n + 1);
    };
    ws.onclose = (event) => setStatus(`CLOSED, code ${event.code} ${event.reason ?? ''}`);
    return () => {
      ws.onclose = null;
      ws.close();
    };
  }, [attempt]);

  const retry = () => {
    setStatus('connecting…');
    setHello('');
    setTelemetry(0);
    setAttempt((n) => n + 1);
  };

  return (
    <ScrollView contentInsetAdjustmentBehavior="automatic" contentContainerStyle={styles.page}>
      <Text style={styles.line}>{url}</Text>
      <Text style={styles.status}>{status}</Text>
      <Text style={styles.line}>telemetry messages: {telemetry}</Text>
      <Pressable onPress={retry} style={styles.button} accessibilityRole="button">
        <Text style={styles.buttonText}>Reconnect</Text>
      </Pressable>
      <Text style={styles.hello}>{hello || 'no hello yet'}</Text>
    </ScrollView>
  );
}

const styles = StyleSheet.create({
  page: { padding: 16, gap: 12, backgroundColor: '#fff' },
  line: { fontSize: 16, color: '#111' },
  status: { fontSize: 24, fontWeight: '700', color: '#111' },
  button: { backgroundColor: '#1d4ed8', padding: 14, borderRadius: 8, alignItems: 'center' },
  buttonText: { color: '#fff', fontSize: 16, fontWeight: '600' },
  hello: { fontFamily: 'Courier', fontSize: 12, color: '#111' },
});
