import { parseServerUrl } from './serverUrl';

test.each([
  ['ws://192.168.1.20:8080/ws', 'ws://192.168.1.20:8080/ws'],
  ['  wss://demo.onrender.com/ws ', 'wss://demo.onrender.com/ws'],
  ['192.168.1.20:8080', 'ws://192.168.1.20:8080/ws'],
  ['ws://laptop.local:8080/', 'ws://laptop.local:8080/ws'],
  ['WS://laptop:8080', 'ws://laptop:8080/ws'],
])('%s', (typed, want) => {
  expect(parseServerUrl(typed)).toBe(want);
});

test.each(['', 'http://laptop:8080', 'ws://', 'two words', 'ws://host:port/ws', 'ws://host:99999/ws'])('refuses "%s"', (typed) => {
  expect(parseServerUrl(typed)).toBeNull();
});
