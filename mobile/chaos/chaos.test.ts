/**
 * The app's real connection code against a real server that dies. Run with
 * `npm run chaos`; it needs Go and takes about a minute. Not part of `npm test`.
 *
 * The app talks to a small proxy, so that the connection can also be cut while the
 * server lives on.
 */
import { spawn, type ChildProcess } from 'child_process';
import { once } from 'events';
import { createConnection, createServer, type AddressInfo, type Server, type Socket } from 'net';
import { join } from 'path';

import { createMonitor } from '../src/monitor/createMonitor';
import { VEHICLE_STATES } from '../src/protocol/messages';

const SERVER = join(__dirname, '../../backend/bin/server');
const TOKEN = 'chaos-test-token-1234';
const PORT = 18_090;

let server: ChildProcess | undefined;
let proxy: Server;
const links = new Set<Socket>();

const monitor = createMonitor({
  createSocket: (url) => new WebSocket(url),
  random: Math.random,
  now: () => performance.now(),
  buzz: () => {},
  log: () => {},
});

const wait = (ms: number) => new Promise((resolve) => setTimeout(resolve, ms));

async function until(what: string, condition: () => boolean | Promise<boolean>, ms = 20_000) {
  for (const end = Date.now() + ms; Date.now() < end; await wait(5)) {
    if (await condition()) return;
  }
  throw new Error(`gave up waiting until ${what}; the app shows ${monitor.display()}`);
}

const get = (path: string) => fetch(`http://127.0.0.1:${PORT}${path}`).then((r) => r.json());

async function startServer() {
  // 50 ticks a second: jitter_hover then goes from INSIDE to BREACH in half a second.
  server = spawn(SERVER, { env: { ...process.env, PORT: String(PORT), SIM_TOKEN: TOKEN, TICK_HZ: '50' }, stdio: 'ignore' });
  await until('the server answers', () => get('/healthz').then(() => true, () => false));
}

async function stopServer(signal: NodeJS.Signals) {
  const exited = once(server!, 'exit');
  server!.kill(signal);
  await exited;
}

/** Four changes of state follow within a second. */
async function fly() {
  const post = () =>
    fetch(`http://127.0.0.1:${PORT}/v1/sim/scenario`, {
      method: 'POST',
      headers: { Authorization: `Bearer ${TOKEN}` },
      body: '{"name":"jitter_hover"}',
    });
  // The server takes one request a second and answers 429 to the rest.
  await until('the scenario starts', () => post().then((r) => r.ok));
}

const isVehicleState = (display: string) => (VEHICLE_STATES as readonly string[]).includes(display);
const isLive = () => isVehicleState(monitor.display());
const listed = (instance: string) =>
  monitor.alerts.get().filter((i) => i.instanceId === instance).map((i) => i.alert.seq).reverse();

/** Everything the server has sent so far is listed, once, in order. */
async function expectComplete() {
  const { instance_id, alerts } = await get('/v1/alerts');
  const want = alerts.map((a: { seq: number }) => a.seq);
  await until('every alert has arrived', () => listed(instance_id).length >= want.length);
  expect(listed(instance_id).slice(0, want.length)).toEqual(want);
  const keys = monitor.alerts.get().map((i) => i.key);
  expect(new Set(keys).size).toBe(keys.length);
}

beforeAll(async () => {
  proxy = createServer((client) => {
    const upstream = createConnection(PORT, '127.0.0.1');
    for (const [a, b] of [[client, upstream], [upstream, client]]) {
      links.add(a);
      a.on('error', () => {});
      a.on('close', () => {
        links.delete(a);
        b.destroy();
      });
      a.pipe(b);
    }
  });
  proxy.listen(0, '127.0.0.1');
  await once(proxy, 'listening');
  await startServer();
  monitor.start(`ws://127.0.0.1:${(proxy.address() as AddressInfo).port}/ws`);
  await until('the app is live', isLive);
});

afterAll(() => {
  monitor.setAppActive(false);
  server?.kill('SIGKILL');
  links.forEach((link) => link.destroy());
  proxy.close();
});

test('the connection is cut 8 times while alerts are on their way: none is lost or doubled', async () => {
  for (let i = 0; i < 8; i++) {
    await fly();
    await wait(Math.random() * 900);
    links.forEach((link) => link.destroy());
    await until('the app notices', () => !isLive());
    await until('the app is live again', isLive);
    await expectComplete();
  }
  expect(monitor.session.get().restarted).toBe(false);
  expect(monitor.alerts.get().length).toBeGreaterThanOrEqual(8); // each flight gives at least one
}, 120_000);

test.each<NodeJS.Signals>(['SIGKILL', 'SIGTERM', 'SIGKILL', 'SIGTERM'])('the server goes away in mid-alert with %s and comes back', async (signal) => {
  const before = monitor.session.get().instanceId;
  const known = new Set(monitor.alerts.get().map((i) => i.instanceId)).add(before!);
  monitor.dismissRestarted();
  const earlier = listed(before!).length;
  await fly();
  await until('the first alerts of this flight arrive', () => listed(before!).length >= earlier + 2);

  await stopServer(signal);
  await until('the app notices', () => !isLive(), 500);
  const seen = listed(before!).length;
  for (let i = 0; i < 100; i++) {
    expect(isVehicleState(monitor.display())).toBe(false); // for a whole second
    await wait(10);
  }

  await startServer();
  await until('the app is live again', isLive);
  expect(monitor.session.get()).toMatchObject({ restarted: true });
  expect(monitor.session.get().instanceId).not.toBe(before);
  await fly();
  await until('a breach from the new server arrives', () =>
    monitor.alerts.get().some((i) => !known.has(i.instanceId) && i.alert.to === 'BREACH'),
  );
  await expectComplete();
  expect(listed(before!)).toHaveLength(seen); // the old alerts are still there, once
}, 60_000);
