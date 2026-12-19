import Constants from 'expo-constants';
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

/**
 * Where to look for the server until someone sets an address. In development Expo Go
 * loads the app from the laptop, so hostUri holds the address of the laptop, and the
 * Go server runs on port 8080 of the same machine.
 */
export function defaultServerUrl(): string {
  const laptop = Constants.expoConfig?.hostUri?.split(':')[0] ?? 'localhost';
  return process.env.EXPO_PUBLIC_SERVER_URL ?? `ws://${laptop}:8080/ws`;
}
