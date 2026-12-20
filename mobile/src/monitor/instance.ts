import * as Haptics from 'expo-haptics';

import { createMonitor } from './createMonitor';

/** The one monitor of the app. It lives outside React, so no re-render can touch it. */
export const monitor = createMonitor({
  createSocket: (url) => new WebSocket(url),
  random: Math.random,
  now: () => performance.now(),
  log: (text) => console.log(`[monitor] ${text}`),
  buzz(kind) {
    const { Error, Warning } = Haptics.NotificationFeedbackType;
    // Not every device can vibrate. That must not break the alert itself.
    Haptics.notificationAsync(kind === 'breach' ? Error : Warning).catch(() => {});
  },
});

/** The deployed server (Render, free tier). It sleeps when idle; the app shows "reconnecting" while it wakes. */
export const PUBLIC_SERVER_URL = 'wss://geofence-monitor.onrender.com/ws';

/**
 * Where to look for the server until someone sets an address in Settings. To use a server
 * on a laptop instead: EXPO_PUBLIC_SERVER_URL=ws://<laptop-ip>:8080/ws npx expo start
 */
export function defaultServerUrl(): string {
  return process.env.EXPO_PUBLIC_SERVER_URL || PUBLIC_SERVER_URL;
}
