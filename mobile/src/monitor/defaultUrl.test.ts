import { defaultServerUrl, PUBLIC_SERVER_URL } from './instance';

// What ships must reach the public server from anywhere, over TLS: never a laptop.
test('the default server is the public one, over wss', () => {
  delete process.env.EXPO_PUBLIC_SERVER_URL;
  expect(defaultServerUrl()).toBe(PUBLIC_SERVER_URL);
  expect(PUBLIC_SERVER_URL).toMatch(/^wss:\/\/[a-z0-9-]+\.onrender\.com\/ws$/);
});

test('EXPO_PUBLIC_SERVER_URL overrides it, for running against a laptop', () => {
  process.env.EXPO_PUBLIC_SERVER_URL = 'ws://192.168.1.20:8080/ws';
  expect(defaultServerUrl()).toBe('ws://192.168.1.20:8080/ws');
  delete process.env.EXPO_PUBLIC_SERVER_URL;
});
