/**
 * Turns what someone typed into a WebSocket address, or null if it cannot be one.
 * "192.168.1.20:8080" is enough; ws:// and /ws are filled in.
 */
export function parseServerUrl(typed: string): string | null {
  const match = /^(?:(wss?):\/\/)?([a-z0-9.-]+)(?::(\d{1,5}))?(\/\S*)?$/i.exec(typed.trim());
  if (!match) return null;
  const [, scheme = 'ws', host, port, path = '/'] = match;
  if (port !== undefined && (Number(port) < 1 || Number(port) > 65535)) return null;
  const address = port === undefined ? host : `${host}:${port}`;
  return `${scheme.toLowerCase()}://${address}${path === '/' ? '/ws' : path}`;
}
