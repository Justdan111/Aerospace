import { ConnectionManager, type ConnectionStatus, type Socket } from '../connection/ConnectionManager';
import type { Alert, Fence, ServerMessage, Telemetry, VehicleState } from '../protocol/messages';
import { createStore } from '../store/createStore';
import { DATA_MAX_AGE_MS, displayOf, type Display } from './display';

const CLOCK_EVERY_MS = 500;
const TRAIL_EVERY_MS = 1_000;
const TRAIL_POINTS = 60;
const MAX_ALERTS = 500;

export type TrailPoint = { latitude: number; longitude: number };

/** Hot: changes 5 times a second. Only the marker and the numbers may listen to it. */
export type TelemetryState = {
  latest: Telemetry | null;
  /** When latest arrived, on the phone's own clock. null if that can no longer be said. */
  receivedAt: number | null;
  state: VehicleState;
  trail: TrailPoint[];
};

/** Cold: changes when the connection does. */
export type SessionState = {
  status: ConnectionStatus;
  url: string | null;
  fence: Fence | null;
  instanceId: string | null;
  /** The server restarted, and the user has not dismissed the notice. */
  restarted: boolean;
  /** How many restarts were seen on this address. Each new one shows a short notice on the map. */
  restarts: number;
};

export type AlertItem = {
  /** Instance and number together. The number alone starts again when the server does. */
  key: string;
  instanceId: string;
  alert: Alert;
  /**
   * live: seen as it happened. missed: happened while this app was disconnected.
   * history: happened before the app was opened.
   */
  origin: 'live' | 'missed' | 'history';
  acknowledged: boolean;
};

type Deps = {
  createSocket(url: string): Socket;
  random(): number;
  now(): number;
  buzz(kind: 'breach' | 'unknown'): void;
  log(text: string): void;
};

const noTelemetry: TelemetryState = { latest: null, receivedAt: null, state: 'UNKNOWN', trail: [] };

const isUrgent = (alert: Alert) => alert.to === 'BREACH' || alert.to === 'UNKNOWN';

/** Back to INSIDE is good news. Only the urgent ones are worth a tap. */
export const needsAck = (item: AlertItem) => !item.acknowledged && isUrgent(item.alert);

/** The newest alert the user should be looking at. History is acknowledged from the start. */
export const bannerAlert = (items: AlertItem[]) => items.find(needsAck);

export const alertsMissed = (items: AlertItem[]) =>
  items.filter((i) => !i.acknowledged && i.origin === 'missed').length;

export const unacknowledged = (items: AlertItem[]) => items.filter(needsAck).length;

/** Connects the ConnectionManager to the stores. Also plain TypeScript. */
export function createMonitor(deps: Deps) {
  const telemetry = createStore<TelemetryState>(noTelemetry);
  const alerts = createStore<AlertItem[]>([]);
  /** Ticks twice a second, so that the age of the data goes up even when nothing arrives. */
  const clock = createStore(deps.now());

  // Alerts up to this number were already there when the current connection began.
  let seqAtHello = 0;
  let originBeforeHello: 'missed' | 'history' = 'history';
  let buzzedForMissed = false;

  const manager = new ConnectionManager({
    createSocket: deps.createSocket,
    random: deps.random,
    now: deps.now,
    log: deps.log,
    onStatus: (status) => session.set({ ...session.get(), status }),
    onMessage: handle,
  });
  const session = createStore<SessionState>({
    status: manager.status,
    url: null,
    fence: null,
    instanceId: null,
    restarted: false,
    restarts: 0,
  });

  function handle(message: ServerMessage) {
    switch (message.type) {
      case 'hello': {
        const before = session.get().instanceId;
        const restart = before !== null && before !== message.instance_id;
        seqAtHello = message.latest_alert_seq;
        originBeforeHello = before === null ? 'history' : 'missed';
        buzzedForMissed = false;
        session.set({
          ...session.get(),
          fence: message.fence,
          instanceId: message.instance_id,
          restarted: session.get().restarted || restart,
          restarts: session.get().restarts + (restart ? 1 : 0),
        });
        // Where the drone flew in the meantime is not known, so the trail starts again.
        telemetry.set({ ...telemetry.get(), state: message.state, trail: [] });
        return;
      }
      case 'telemetry':
        addTelemetry(message);
        return;
      case 'alert':
        addAlert(message);
        return;
      case 'error':
        deps.log(`server error ${message.code}: ${message.message}`);
        return;
      case 'heartbeat':
      case 'pong':
        return; // the ConnectionManager has already counted them as signs of life
    }
  }

  let lastTrailAt = 0;

  function addTelemetry(message: Telemetry) {
    const now = deps.now();
    const before = telemetry.get();
    let { trail } = before;
    if (before.receivedAt !== null && now - before.receivedAt > DATA_MAX_AGE_MS) trail = [];
    if (message.fix >= 3 && (trail.length === 0 || now - lastTrailAt >= TRAIL_EVERY_MS)) {
      trail = [...trail, { latitude: message.lat, longitude: message.lon }].slice(-TRAIL_POINTS);
      lastTrailAt = now;
    }
    telemetry.set({ latest: message, receivedAt: now, state: message.state, trail });
  }

  function addAlert(alert: Alert) {
    const instanceId = session.get().instanceId!; // hello always comes first
    const key = `${instanceId}:${alert.seq}`;
    const items = alerts.get();
    if (items.some((i) => i.key === key)) return;

    const origin: AlertItem['origin'] = alert.seq > seqAtHello ? 'live' : originBeforeHello;
    const item: AlertItem = { key, instanceId, alert, origin, acknowledged: origin === 'history' };
    alerts.set([item, ...items].slice(0, MAX_ALERTS));

    // A replayed alert is old news about the state: hello already said how things are now.
    if (origin === 'live') telemetry.set({ ...telemetry.get(), state: alert.to });

    if (origin === 'history' || !isUrgent(alert)) return;
    if (origin === 'missed') {
      if (buzzedForMissed) return;
      buzzedForMissed = true;
    }
    deps.buzz(alert.to === 'BREACH' ? 'breach' : 'unknown');
  }

  let ticking: ReturnType<typeof setInterval> | undefined;
  let active = true;

  function setTicking() {
    clearInterval(ticking);
    clock.set(deps.now());
    if (active && session.get().url !== null) {
      ticking = setInterval(() => clock.set(deps.now()), CLOCK_EVERY_MS);
    }
  }

  function dataAgeMs(): number | null {
    const { receivedAt } = telemetry.get();
    // Telemetry can be newer than the last tick of the clock.
    return receivedAt === null ? null : Math.max(0, clock.get() - receivedAt);
  }

  return {
    telemetry,
    session,
    alerts,

    start(url: string) {
      if (url !== session.get().url) {
        telemetry.set(noTelemetry);
        alerts.set([]);
        session.set({ ...session.get(), url, fence: null, instanceId: null, restarted: false, restarts: 0 });
      }
      setTicking();
      manager.start(url);
    },
    setAppActive(nowActive: boolean) {
      active = nowActive;
      setTicking();
      // The clock may stand still while the phone sleeps, so the age would come out too young.
      if (!active) telemetry.set({ ...telemetry.get(), receivedAt: null });
      manager.setAppActive(active);
    },
    setOnline: (online: boolean) => manager.setOnline(online),

    acknowledge(key: string) {
      alerts.set(alerts.get().map((i) => (i.key === key ? { ...i, acknowledged: true } : i)));
    },
    acknowledgeAll() {
      alerts.set(alerts.get().map((i) => (i.acknowledged ? i : { ...i, acknowledged: true })));
    },
    dismissRestarted: () => session.set({ ...session.get(), restarted: false }),

    dataAgeMs,
    display(): Display {
      return displayOf(session.get().status.phase, telemetry.get().state, dataAgeMs());
    },
    /** For values that depend on time as well as on the stores. */
    subscribeAll(listener: () => void) {
      const stops = [telemetry, session, clock].map((store) => store.subscribe(listener));
      return () => stops.forEach((stop) => stop());
    },
  };
}

export type Monitor = ReturnType<typeof createMonitor>;
