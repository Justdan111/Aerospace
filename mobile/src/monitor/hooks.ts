import { useSyncExternalStore } from 'react';

import { useStore } from '../store/createStore';
import type { AlertItem, SessionState, TelemetryState } from './createMonitor';
import type { Display } from './display';
import { formatAge } from './format';
import { monitor } from './instance';

export const useTelemetry = <S>(select: (state: TelemetryState) => S) => useStore(monitor.telemetry, select);
export const useSession = <S>(select: (state: SessionState) => S) => useStore(monitor.session, select);
export const useAlerts = <S>(select: (items: AlertItem[]) => S) => useStore(monitor.alerts, select);

// These two depend on time too. They return text, so the component renders again only
// when the text is different, not at every tick.
export const useDisplay = (): Display => useSyncExternalStore(monitor.subscribeAll, monitor.display);
export const useDataAge = (): string =>
  useSyncExternalStore(monitor.subscribeAll, () => formatAge(monitor.dataAgeMs()));
