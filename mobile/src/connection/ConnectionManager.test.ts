import type { ServerMessage } from '../protocol/messages';
import { ConnectionManager, type ConnectionStatus } from './ConnectionManager';
import { FakeSocket, golden } from './fakeSocket';

beforeEach(() => jest.useFakeTimers());
afterEach(() => jest.useRealTimers());

function setup(random = () => 1) {
  const sockets: FakeSocket[] = [];
  const phases: string[] = [];
  const statuses: ConnectionStatus[] = [];
  const messages: ServerMessage[] = [];
  const logs: string[] = [];
  const manager = new ConnectionManager({
    createSocket: (url) => {
      const socket = new FakeSocket(url);
      sockets.push(socket);
      return socket;
    },
    random,
    now: () => performance.now(),
    onStatus: (s: ConnectionStatus) => {
      statuses.push(s);
      if (phases.at(-1) !== s.phase) phases.push(s.phase);
    },
    onMessage: (m) => messages.push(m),
    log: (text) => logs.push(text),
  });
  const last = () => sockets[sockets.length - 1];
  const open = () => sockets.filter((s) => !s.closed).length;
  /** Starts and completes the first connection. */
  const goLive = (hello = {}) => {
    manager.start('ws://test/ws');
    last().receive(golden('hello', hello));
  };
  return { manager, sockets, phases, statuses, messages, logs, last, open, goLive };
}

test('connects, goes live on hello, and asks for every alert', () => {
  const t = setup();
  expect(t.manager.status.phase).toBe('idle');
  t.goLive();
  expect(t.phases).toEqual(['connecting', 'live']);
  expect(t.last().url).toBe('ws://test/ws');
  expect(t.last().sentOfType('resume')).toEqual([golden('resume', { last_alert_seq: 0 })]);
  expect(t.messages.map((m) => m.type)).toEqual(['hello']);
});

test('an open socket without hello is not live, and is given up after 10 s', () => {
  const t = setup();
  t.manager.start('ws://test/ws');
  t.last().receive(golden('telemetry'));
  expect(t.manager.status.phase).toBe('connecting');
  expect(t.messages).toEqual([]);
  jest.advanceTimersByTime(9_999);
  expect(t.last().closed).toBe(false);
  jest.advanceTimersByTime(1);
  expect(t.last().closed).toBe(true);
  expect(t.manager.status.phase).toBe('reconnecting');
});

test('pings every 5 s while live', () => {
  const t = setup();
  t.goLive();
  for (let i = 0; i < 4; i++) {
    jest.advanceTimersByTime(5_000);
    t.last().receive(golden('heartbeat'));
  }
  expect(t.last().sentOfType('ping')).toHaveLength(4);
  expect(typeof t.last().sentOfType('ping')[0].client_time).toBe('number');
});

test('12 s of silence is stale, and 3 s more replaces the socket', () => {
  const t = setup();
  t.goLive();
  jest.advanceTimersByTime(11_999);
  expect(t.manager.status.phase).toBe('live');
  jest.advanceTimersByTime(1);
  expect(t.manager.status.phase).toBe('stale');
  expect(t.open()).toBe(1);
  jest.advanceTimersByTime(3_000);
  expect(t.manager.status.phase).toBe('reconnecting');
  expect(t.open()).toBe(0);
  jest.advanceTimersByTime(1_000);
  expect(t.sockets).toHaveLength(2);
});

test.each(['telemetry', 'heartbeat', 'pong', 'alert'])('a %s counts as a sign of life', (type) => {
  const t = setup();
  t.goLive();
  jest.advanceTimersByTime(11_000);
  t.last().receive(golden(type));
  jest.advanceTimersByTime(11_000);
  expect(t.manager.status.phase).toBe('live');
});

test('a message while stale makes it live again on the same socket', () => {
  const t = setup();
  t.goLive();
  jest.advanceTimersByTime(13_000);
  t.last().receive(golden('heartbeat'));
  jest.advanceTimersByTime(5_000);
  expect(t.phases).toEqual(['connecting', 'live', 'stale', 'live']);
  expect(t.sockets).toHaveLength(1);
});

test.each([1000, 1001, 1006, 1008, 1009, 1011, 4001])('close code %i means reconnect and resume', (code) => {
  const t = setup();
  t.goLive();
  t.last().receive(golden('alert', { seq: 18 }));
  t.last().end(code);
  expect(t.manager.status.phase).toBe('reconnecting');
  jest.advanceTimersByTime(1_000);
  expect(t.sockets).toHaveLength(2);
  t.last().receive(golden('hello'));
  expect(t.manager.status.phase).toBe('live');
  expect(t.last().sentOfType('resume')).toEqual([golden('resume', { last_alert_seq: 18 })]);
  // Only these two point to a fault on our side.
  expect(t.logs.filter((l) => l.includes('our fault?'))).toHaveLength(code === 1008 || code === 1009 ? 1 : 0);
});

test('a different instance starts from alert 0', () => {
  const t = setup();
  t.goLive();
  t.last().receive(golden('alert', { seq: 18 }));
  t.last().end(1001);
  jest.advanceTimersByTime(1_000);
  t.last().receive(golden('hello', { instance_id: 'OTHER' }));
  expect(t.last().sentOfType('resume')).toEqual([golden('resume', { instance_id: 'OTHER', last_alert_seq: 0 })]);
});

test('waits double up to 15 s and reset after a hello', () => {
  const t = setup();
  t.manager.start('ws://test/ws');
  const waits: number[] = [];
  for (let i = 0; i < 7; i++) {
    const before = t.sockets.length;
    t.last().end(1006);
    let waited = 0;
    while (t.sockets.length === before) {
      jest.advanceTimersByTime(500);
      waited += 500;
    }
    waits.push(waited);
  }
  expect(waits).toEqual([1000, 2000, 4000, 8000, 15000, 15000, 15000]);
  t.last().receive(golden('hello'));
  t.last().end(1006);
  const before = t.sockets.length;
  jest.advanceTimersByTime(1_000);
  expect(t.sockets).toHaveLength(before + 1);
});

test('a late onclose from an old socket changes nothing', () => {
  const t = setup();
  t.goLive();
  const old = t.last();
  const lateClose = old.onclose!; // what the platform may still call
  const lateMessage = old.onmessage!;
  t.manager.setAppActive(false);
  t.manager.setAppActive(true);
  t.last().receive(golden('hello'));
  expect(t.sockets).toHaveLength(2);

  lateClose({ code: 1006 });
  lateMessage({ data: JSON.stringify(golden('alert', { seq: 99 })) });
  jest.advanceTimersByTime(10_000);
  expect(t.manager.status.phase).toBe('live');
  expect(t.sockets).toHaveLength(2);
  expect(t.open()).toBe(1);
  expect(t.messages.some((m) => m.type === 'alert')).toBe(false);
});

test('background closes cleanly and stays quiet; active connects at once', () => {
  const t = setup();
  t.goLive();
  t.manager.setAppActive(false);
  expect(t.manager.status.phase).toBe('idle');
  expect(t.open()).toBe(0);
  jest.advanceTimersByTime(600_000);
  expect(t.sockets).toHaveLength(1);
  t.manager.setAppActive(true);
  expect(t.sockets).toHaveLength(2);
  t.manager.setAppActive(true); // repeated events are harmless
  expect(t.sockets).toHaveLength(2);
});

test('losing the network shows offline at once', () => {
  const t = setup();
  t.goLive();
  t.manager.setOnline(false);
  expect(t.manager.status.phase).toBe('offline');
  expect(t.open()).toBe(0);
});

test('getting the network back reconnects at once, without waiting for the backoff', () => {
  const t = setup();
  t.goLive();
  t.manager.setOnline(false);
  jest.advanceTimersByTime(60_000);
  const before = t.sockets.length;
  t.manager.setOnline(true);
  expect(t.sockets).toHaveLength(before + 1);
  expect(t.open()).toBe(1);
  expect(t.manager.status.phase).toBe('reconnecting');
});

test('"no network" is a hint: it keeps trying, and a hello proves it wrong', () => {
  const t = setup();
  t.goLive();
  t.manager.setOnline(false);
  jest.advanceTimersByTime(1_000);
  expect(t.sockets).toHaveLength(2);
  expect(t.manager.status.phase).toBe('offline'); // still honest while trying
  t.last().receive(golden('hello'));
  expect(t.manager.status.phase).toBe('live');
});

test('network changes in the background do not connect', () => {
  const t = setup();
  t.goLive();
  t.manager.setAppActive(false);
  t.manager.setOnline(false);
  t.manager.setOnline(true);
  expect(t.manager.status.phase).toBe('idle');
  expect(t.sockets).toHaveLength(1);
});

test('active and network-regained together leave one socket', () => {
  const t = setup();
  t.goLive();
  t.manager.setOnline(false);
  t.manager.setAppActive(false);
  t.manager.setAppActive(true);
  t.manager.setOnline(true);
  expect(t.open()).toBe(1);
  jest.advanceTimersByTime(9_000);
  expect(t.open()).toBe(1);
});

test('a new server address forgets the old instance', () => {
  const t = setup();
  t.goLive();
  t.last().receive(golden('alert', { seq: 18 }));
  t.manager.start('ws://other/ws');
  expect(t.open()).toBe(1);
  expect(t.last().url).toBe('ws://other/ws');
  t.last().receive(golden('hello'));
  expect(t.last().sentOfType('resume')).toEqual([golden('resume', { last_alert_seq: 0 })]);
});

test('junk and unknown messages do no harm and are logged once each', () => {
  const t = setup();
  t.goLive();
  for (let i = 0; i < 5; i++) {
    t.last().receive('not json');
    t.last().receive({ v: 1, type: 'weather' });
  }
  expect(t.manager.status.phase).toBe('live');
  expect(t.messages.map((m) => m.type)).toEqual(['hello']);
  expect(t.logs).toHaveLength(2);
});

test('an address the platform refuses is a failed attempt, not a crash', () => {
  const phases: string[] = [];
  const manager = new ConnectionManager({
    createSocket: () => {
      throw new SyntaxError('bad url');
    },
    random: () => 1,
    now: () => 0,
    onStatus: (s) => phases.push(s.phase),
    onMessage: () => {},
    log: () => {},
  });
  manager.start('nonsense');
  expect(phases.at(-1)).toBe('reconnecting');
});

test('telemetry does not report a status: nothing about the connection changed', () => {
  const t = setup();
  t.goLive();
  const before = t.statuses.length;
  for (let i = 0; i < 50; i++) t.last().receive(golden('telemetry'));
  expect(t.statuses).toHaveLength(before);
});
