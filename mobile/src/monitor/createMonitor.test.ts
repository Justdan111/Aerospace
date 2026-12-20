import { FakeSocket, golden } from '../connection/fakeSocket';
import { alertsMissed, bannerAlert, createMonitor, unacknowledged } from './createMonitor';

beforeEach(() => jest.useFakeTimers());
afterEach(() => jest.useRealTimers());

function setup() {
  const sockets: FakeSocket[] = [];
  const buzzes: string[] = [];
  const monitor = createMonitor({
    createSocket: (url) => {
      const socket = new FakeSocket(url);
      sockets.push(socket);
      return socket;
    },
    random: () => 1,
    now: () => performance.now(),
    buzz: (kind) => buzzes.push(kind),
    log: () => {},
  });
  const receive = (name: string, changes = {}) => sockets[sockets.length - 1].receive(golden(name, changes));
  const goLive = (hello = {}) => {
    monitor.start('ws://test/ws');
    receive('hello', { latest_alert_seq: 0, state: 'INSIDE', ...hello });
  };
  const items = () => monitor.alerts.get();
  const seqs = () => items().map((i) => i.alert.seq);
  /** The connection drops and comes back. */
  const reconnect = (hello = {}) => {
    sockets[sockets.length - 1].end(1006);
    jest.advanceTimersByTime(1_000);
    receive('hello', hello);
  };
  return { monitor, sockets, buzzes, receive, goLive, reconnect, items, seqs };
}

test('hello brings the fence and telemetry brings the state', () => {
  const t = setup();
  expect(t.monitor.display()).toBe('PAUSED');
  t.goLive();
  expect(t.monitor.session.get().fence?.name).toBe('demo-field');
  expect(t.monitor.display()).toBe('NO_DATA');
  t.receive('telemetry', { state: 'WARNING' });
  expect(t.monitor.display()).toBe('WARNING');
});

test('data age runs on the clock of the phone, whatever the server says the time is', () => {
  const t = setup();
  t.goLive({ server_time: '1999-01-01T00:00:00Z' });
  t.receive('telemetry', { state: 'INSIDE' });
  t.receive('heartbeat', { server_time: '2099-01-01T00:00:00Z' });
  expect(t.monitor.dataAgeMs()).toBe(0);
  jest.setSystemTime(Date.now() + 3_600_000); // someone changes the time on the phone
  jest.advanceTimersByTime(2_000);
  expect(t.monitor.dataAgeMs()).toBe(2_000);
  expect(t.monitor.display()).toBe('INSIDE');
});

test('the server time of an alert is for showing only: the age of the data ignores it', () => {
  const t = setup();
  t.goLive();
  t.receive('telemetry', { state: 'WARNING' });
  jest.advanceTimersByTime(1_000);
  for (const [seq, server_time] of [[1, '1999-01-01T00:00:00Z'], [2, '2099-01-01T00:00:00Z']] as const) {
    t.receive('alert', { seq, server_time });
    expect(t.monitor.dataAgeMs()).toBe(1_000);
    expect(t.monitor.display()).toBe('BREACH');
  }
  jest.advanceTimersByTime(2_500);
  expect(t.monitor.display()).toBe('NO_DATA');
});

test('heartbeats without telemetry: the link is fine but the state is not shown', () => {
  const t = setup();
  t.goLive();
  t.receive('telemetry', { state: 'INSIDE' });
  for (let i = 0; i < 4; i++) {
    jest.advanceTimersByTime(1_000);
    t.receive('heartbeat');
  }
  expect(t.monitor.session.get().status.phase).toBe('live');
  expect(t.monitor.display()).toBe('NO_DATA');
});

test('offline hides INSIDE at once', () => {
  const t = setup();
  t.goLive();
  t.receive('telemetry', { state: 'INSIDE' });
  t.monitor.setOnline(false);
  expect(t.monitor.display()).toBe('OFFLINE');
});

test('a new alert changes the state at once and buzzes', () => {
  const t = setup();
  t.goLive();
  t.receive('telemetry', { state: 'WARNING' });
  t.receive('alert', { seq: 1 });
  expect(t.monitor.display()).toBe('BREACH');
  expect(t.buzzes).toEqual(['breach']);
  t.receive('alert_unknown', { seq: 2 });
  t.receive('alert', { seq: 3, from: 'UNKNOWN', to: 'INSIDE' });
  expect(t.buzzes).toEqual(['breach', 'unknown']);
});

test('alerts from before the app was opened are history: listed, but no buzz or banner', () => {
  const t = setup();
  t.goLive({ latest_alert_seq: 2 });
  t.receive('alert', { seq: 1 });
  t.receive('alert', { seq: 2, from: 'BREACH', to: 'INSIDE' });
  expect(t.seqs()).toEqual([2, 1]);
  expect(t.items().map((i) => i.origin)).toEqual(['history', 'history']);
  expect(t.buzzes).toEqual([]);
  expect(bannerAlert(t.items())).toBeUndefined();
});

test('missed alerts are listed after a reconnect, marked, and do not turn the state back', () => {
  const t = setup();
  t.goLive();
  t.receive('alert', { seq: 1, to: 'WARNING' });
  t.reconnect({ latest_alert_seq: 3, state: 'INSIDE' });
  t.receive('telemetry', { state: 'INSIDE' });
  t.receive('alert', { seq: 2, from: 'WARNING', to: 'BREACH' });
  expect(t.monitor.display()).toBe('INSIDE');
  t.receive('alert', { seq: 3, from: 'BREACH', to: 'INSIDE' });
  expect(t.seqs()).toEqual([3, 2, 1]);
  expect(t.items().map((i) => i.origin)).toEqual(['missed', 'missed', 'live']);
  expect(alertsMissed(t.items())).toBe(2);
  expect(bannerAlert(t.items())?.alert.seq).toBe(2);
});

test('several missed breaches buzz once', () => {
  const t = setup();
  t.goLive();
  t.reconnect({ latest_alert_seq: 4 });
  for (const seq of [1, 2, 3, 4]) t.receive('alert', { seq });
  expect(t.buzzes).toEqual(['breach']);
  t.receive('alert', { seq: 5 });
  expect(t.buzzes).toEqual(['breach', 'breach']);
});

test('the same alert twice is listed and buzzes once', () => {
  const t = setup();
  t.goLive();
  t.receive('alert', { seq: 1 });
  t.receive('alert', { seq: 1 });
  t.reconnect({ latest_alert_seq: 1 });
  t.receive('alert', { seq: 1 });
  expect(t.seqs()).toEqual([1]);
  expect(t.buzzes).toEqual(['breach']);
});

test('after a server restart the same number is a different alert', () => {
  const t = setup();
  t.goLive();
  t.receive('alert', { seq: 1 });
  expect(t.monitor.session.get().restarted).toBe(false);
  t.reconnect({ instance_id: 'OTHER', latest_alert_seq: 1 });
  t.receive('alert', { seq: 1 });
  expect(t.items().map((i) => i.instanceId)).toEqual(['OTHER', 'TESTINSTANCE']);
  expect(t.monitor.session.get()).toMatchObject({ instanceId: 'OTHER', restarted: true });
  t.monitor.dismissRestarted();
  expect(t.monitor.session.get().restarted).toBe(false);
});

test('acknowledging clears the banner and keeps the alert', () => {
  const t = setup();
  t.goLive();
  t.receive('alert', { seq: 1 });
  t.receive('alert', { seq: 2 });
  t.monitor.acknowledge(t.items()[0].key);
  expect(bannerAlert(t.items())?.alert.seq).toBe(1);
  t.monitor.acknowledgeAll();
  expect(bannerAlert(t.items())).toBeUndefined();
  expect(t.seqs()).toEqual([2, 1]);
});

test('the trail has one point a second, at most 60, and never bridges a gap in the data', () => {
  const t = setup();
  t.goLive();
  for (let i = 0; i < 5 * 70; i++) {
    t.receive('telemetry', { lat: 9 + i * 1e-5 });
    jest.advanceTimersByTime(200);
  }
  const { trail } = t.monitor.telemetry.get();
  expect(trail).toHaveLength(60);
  expect(trail[59].latitude - trail[58].latitude).toBeCloseTo(5e-5, 9);
  t.reconnect();
  t.receive('telemetry');
  expect(t.monitor.telemetry.get().trail).toHaveLength(1);
});

test('a position without a GPS fix is not drawn into the trail', () => {
  const t = setup();
  t.goLive();
  t.receive('telemetry_state_unknown');
  expect(t.monitor.telemetry.get().trail).toEqual([]);
});

test('the background stops everything, and old data has no age after it', () => {
  const t = setup();
  t.goLive();
  t.receive('telemetry', { state: 'INSIDE' });
  t.monitor.setAppActive(false);
  expect(jest.getTimerCount()).toBe(0);
  expect(t.monitor.display()).toBe('PAUSED');
  t.monitor.setAppActive(true);
  expect(t.monitor.display()).toBe('CONNECTING');
  expect(t.monitor.dataAgeMs()).toBeNull();
});

test('another server starts with empty lists, and is not a restart', () => {
  const t = setup();
  t.goLive();
  t.receive('telemetry');
  t.receive('alert', { seq: 1 });
  t.monitor.start('ws://other/ws');
  expect(t.items()).toEqual([]);
  expect(t.monitor.telemetry.get().latest).toBeNull();
  t.receive('hello', { instance_id: 'OTHER', latest_alert_seq: 1 });
  expect(t.monitor.session.get().restarted).toBe(false);
  t.receive('alert', { seq: 1 });
  expect(t.items()[0].origin).toBe('history');
});

test('only breaches and lost positions ask to be acknowledged', () => {
  const t = setup();
  t.goLive();
  t.receive('alert', { seq: 1, to: 'WARNING' });
  t.receive('alert', { seq: 2, to: 'INSIDE' });
  expect(unacknowledged(t.items())).toBe(0);
  t.receive('alert', { seq: 3 });
  t.receive('alert_unknown', { seq: 4 });
  expect(unacknowledged(t.items())).toBe(2);
});
