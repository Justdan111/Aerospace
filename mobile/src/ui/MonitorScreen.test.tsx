import NetInfo from '@react-native-community/netinfo';
import { act, fireEvent, render, screen } from '@testing-library/react-native';
import * as Haptics from 'expo-haptics';
import { AppState } from 'react-native';
import MapView, { Marker, Polygon } from 'react-native-maps';

import { FakeSocket, golden } from '../connection/fakeSocket';
import { monitor } from '../monitor/instance';
import { useMonitorLifecycle } from '../monitor/useMonitorLifecycle';
import { AlertsScreen } from './AlertsScreen';
import { MonitorScreen } from './MonitorScreen';
import { SettingsScreen } from './SettingsScreen';

let sockets: FakeSocket[] = [];
let run = 0;

beforeEach(async () => {
  jest.useFakeTimers();
  sockets = [];
  globalThis.WebSocket = class extends FakeSocket {
    constructor(url: string) {
      super(url);
      sockets.push(this);
    }
  } as never;
  monitor.setAppActive(true);
  monitor.setOnline(true);
  monitor.start(`ws://test${run++}/ws`); // another address: everything starts empty
});
afterEach(async () => {
  await act(() => monitor.setAppActive(false));
  jest.useRealTimers();
});

const receive = (name: string, changes = {}) =>
  act(() => sockets[sockets.length - 1].receive(golden(name, changes)));
const hello = (changes = {}) => receive('hello', { latest_alert_seq: 0, state: 'INSIDE', ...changes });
const after = (ms: number) => act(() => jest.advanceTimersByTime(ms));
const calls = (component: unknown) => (component as jest.Mock).mock.calls.length;

test('waits for the fence, then draws it with the drone', async () => {
  await render(<MonitorScreen />);
  expect(screen.queryByTestId('map')).toBeNull();
  await hello();
  expect(screen.getByTestId('map')).toBeTruthy();
  expect(screen.getAllByTestId('polygon')).toHaveLength(2);
  expect(screen.queryByTestId('marker')).toBeNull();
  await receive('telemetry', { state: 'INSIDE' });
  expect(screen.getByTestId('marker').props.coordinate).toEqual({ latitude: 9.0774, longitude: 7.4041 });
});

test.each([
  ['INSIDE', '✓'],
  ['WARNING', '!'],
  ['BREACH', '✕'],
  ['UNKNOWN', '?'],
])('%s is shown in words and with its own icon, on the bar and on the marker', async (state, icon) => {
  await render(<MonitorScreen />);
  await hello();
  await receive('telemetry', { state });
  expect(screen.getAllByText(state)).toHaveLength(2);
  expect(screen.getAllByText(icon)).toHaveLength(2);
});

test('when the link dies, INSIDE is gone from the whole screen and the numbers are marked old', async () => {
  await render(<MonitorScreen />);
  await hello();
  await receive('telemetry', { state: 'INSIDE' });
  expect(screen.getAllByText('INSIDE')).toHaveLength(2);
  await act(() => monitor.setOnline(false));
  expect(screen.queryByText(/INSIDE/)).toBeNull();
  expect(screen.getAllByText('OFFLINE')).toHaveLength(2);
  expect(screen.getByText(/last known/i)).toBeTruthy();
});

test('silence on an open connection turns INSIDE into NO DATA by itself', async () => {
  await render(<MonitorScreen />);
  await hello();
  await receive('telemetry', { state: 'INSIDE' });
  await after(3_600);
  expect(screen.queryByText(/INSIDE/)).toBeNull();
  expect(screen.getAllByText('NO DATA')).toHaveLength(2);
});

test('the map always says that the data is simulated, also while offline', async () => {
  await render(<MonitorScreen />);
  await hello();
  expect(screen.getByText('SIMULATED DATA · fictional fence')).toBeTruthy();
  expect(screen.getByTestId('map')).toHaveProp('mapType', 'mutedStandard');
  expect(screen.getByTestId('map')).toHaveProp('showsPointsOfInterests', false);
  await receive('alert', { seq: 1 });
  await act(() => monitor.setOnline(false));
  expect(screen.getByText('SIMULATED DATA · fictional fence')).toBeTruthy();
});

test('an unknown heading has no arrow', async () => {
  await render(<MonitorScreen />);
  await hello();
  await receive('telemetry');
  expect(screen.getByTestId('heading-arrow')).toHaveStyle({ transform: [{ rotate: '72.5deg' }] });
  await receive('telemetry_heading_unknown');
  expect(screen.queryByTestId('heading-arrow')).toBeNull();
  expect(screen.getByText('unknown')).toBeTruthy();
});

// Only guards the setting. Whether the marker is in the right place can only be seen on
// a device: this bug was found there, with every test passing.
test('the marker view is kept, so that the map centres the right thing', async () => {
  await render(<MonitorScreen />);
  await hello();
  await receive('telemetry', { state: 'INSIDE' });
  expect(screen.getByLabelText('Drone, INSIDE').props.collapsable).toBe(false);
});

test('50 telemetry messages move the marker and leave the map and the fence alone', async () => {
  await render(<MonitorScreen />);
  await hello();
  await receive('telemetry');
  const map = calls(MapView);
  const polygons = calls(Polygon);
  const markers = calls(Marker);
  for (let i = 1; i <= 50; i++) {
    await receive('telemetry', { lat: 9.0774 + i * 1e-5, seq_tel: i });
  }
  expect(calls(MapView)).toBe(map);
  expect(calls(Polygon)).toBe(polygons);
  expect(calls(Marker) - markers).toBe(50);
});

test('a breach shows a banner and buzzes; acknowledging removes the banner', async () => {
  await render(<MonitorScreen />);
  await hello();
  await receive('telemetry', { state: 'WARNING' });
  await receive('alert', { seq: 1 });
  expect(Haptics.notificationAsync).toHaveBeenCalledTimes(1);
  expect(Haptics.notificationAsync).toHaveBeenCalledWith('error');
  expect(screen.getByText(/BREACH: outside the allowed area/i)).toBeTruthy();
  await fireEvent.press(screen.getByRole('button', { name: /acknowledge/i }));
  expect(screen.queryByText(/outside the allowed area/i)).toBeNull();
});

test('a server restart shows a short notice on the map, under a breach banner, without a buzz', async () => {
  await render(<MonitorScreen />);
  await hello();
  expect(screen.queryByText(/server restarted/i)).toBeNull(); // the first server is not a restart
  await receive('alert', { seq: 1 });
  const buzzes = calls(Haptics.notificationAsync);
  await act(() => sockets[0].end(1006));
  await after(16_000);
  await hello({ instance_id: 'OTHER' });
  expect(screen.getByText(/server restarted/i)).toBeTruthy();
  expect(screen.getByText(/BREACH: outside the allowed area/i)).toBeTruthy(); // not replaced
  // Both in one column, banner first: the notice can only ever sit below it, never on top.
  const column = screen.getByTestId('map-overlay');
  const texts = JSON.stringify(column.props.children.map((c: { type: { name?: string } }) => c?.type?.name));
  expect(texts).toBe(JSON.stringify(['AlertBanner', 'RestartNotice']));
  expect(calls(Haptics.notificationAsync)).toBe(buzzes);
  await after(4_900);
  expect(screen.getByText(/server restarted/i)).toBeTruthy();
  await after(200);
  expect(screen.queryByText(/server restarted/i)).toBeNull();
  expect(screen.getByText(/BREACH: outside the allowed area/i)).toBeTruthy();
});

test('a second restart shows the notice again', async () => {
  await render(<MonitorScreen />);
  await hello();
  for (const id of ['SECOND', 'THIRD']) {
    await act(() => sockets[sockets.length - 1].end(1006));
    await after(16_000);
    await hello({ instance_id: id });
    expect(screen.getByText(/server restarted/i)).toBeTruthy();
    await after(5_100);
    expect(screen.queryByText(/server restarted/i)).toBeNull();
  }
});

test('the list shows missed alerts, gaps, and what belongs to the previous session', async () => {
  await render(<AlertsScreen />);
  expect(screen.getByText(/no alerts/i)).toBeTruthy();
  await hello();
  await receive('alert', { seq: 1 });
  await act(() => sockets[0].end(1006));
  await after(16_000);
  await hello({ instance_id: 'OTHER', latest_alert_seq: 300 });
  await receive('alert_gap', { seq: 101 });
  expect(screen.getByText(/while disconnected/i)).toBeTruthy();
  expect(screen.getAllByText(/at \d\d:\d\d:\d\d \(server\)/)).toHaveLength(2);
  expect(screen.getByText(/some alerts missed/i)).toBeTruthy();
  expect(screen.getByText(/previous session/i)).toBeTruthy();
  expect(screen.getByText(/server restarted/i)).toBeTruthy();
});

test('settings show the disclaimer and refuse an address that cannot work', async () => {
  await render(<SettingsScreen />);
  expect(screen.getByText(/not a flight-safety system/i)).toBeTruthy();
  const before = sockets.length;
  const input = screen.getByLabelText(/server address/i);
  await fireEvent.changeText(input, 'http://nope');
  await fireEvent.press(screen.getByRole('button', { name: /save/i }));
  expect(screen.getByText(/does not look like/i)).toBeTruthy();
  expect(sockets).toHaveLength(before);
  await fireEvent.changeText(input, '10.0.0.5:8080');
  await fireEvent.press(screen.getByRole('button', { name: /save/i }));
  expect(sockets[sockets.length - 1].url).toBe('ws://10.0.0.5:8080/ws');
});

test('AppState and NetInfo reach the connection', async () => {
  let appState: (s: string) => void = () => {};
  let netInfo: (s: { isConnected: boolean | null }) => void = () => {};
  jest.spyOn(AppState, 'addEventListener').mockImplementation((_, fn) => {
    appState = fn as never;
    return { remove: () => {} } as never;
  });
  (NetInfo.addEventListener as jest.Mock).mockImplementation((fn) => {
    netInfo = fn;
    return () => {};
  });
  function App() {
    useMonitorLifecycle();
    return null;
  }
  await render(<App />);
  await hello();
  expect(monitor.display()).toBe('NO_DATA');
  await act(() => appState('inactive')); // Control Center is open: keep the connection
  await act(() => netInfo({ isConnected: null })); // not known is not "no"
  expect(monitor.session.get().status.phase).toBe('live');
  await act(() => netInfo({ isConnected: false }));
  expect(monitor.display()).toBe('OFFLINE');
  await act(() => appState('background'));
  expect(monitor.display()).toBe('PAUSED');
  await act(() => appState('active'));
  await act(() => netInfo({ isConnected: true }));
  expect(sockets.filter((s) => !s.closed)).toHaveLength(1);
});
