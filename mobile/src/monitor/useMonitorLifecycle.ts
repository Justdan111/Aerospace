import NetInfo from '@react-native-community/netinfo';
import { useEffect } from 'react';
import { AppState } from 'react-native';

import { defaultServerUrl, monitor } from './instance';
import { loadUrl } from './savedUrl';

/** Starts the monitor and passes on what the phone reports. Used once, in the root layout. */
export function useMonitorLifecycle() {
  useEffect(() => {
    monitor.setAppActive(AppState.currentState !== 'background');

    let unmounted = false;
    loadUrl().then((saved) => {
      // The user may already have set an address while this was loading.
      if (!unmounted && monitor.session.get().url === null) monitor.start(saved ?? defaultServerUrl());
    });

    const appState = AppState.addEventListener('change', (next) => {
      // 'inactive' is left out on purpose: iOS reports it when Control Center or a
      // notification covers the app, and the app is still on screen then.
      if (next === 'active') monitor.setAppActive(true);
      if (next === 'background') monitor.setAppActive(false);
    });
    const stopNetInfo = NetInfo.addEventListener(({ isConnected }) => {
      // null means "not known yet". isInternetReachable is not used: a laptop on the
      // same Wi-Fi can be reached without any internet.
      if (isConnected !== null) monitor.setOnline(isConnected);
    });
    return () => {
      unmounted = true;
      appState.remove();
      stopNetInfo();
    };
  }, []);
}
