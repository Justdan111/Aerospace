import { readFileSync } from 'fs';
import { join } from 'path';

import type { Socket } from './ConnectionManager';

/** Test double for WebSocket. Nothing happens unless the test says so. */
export class FakeSocket implements Socket {
  onmessage: ((event: { data?: unknown }) => void) | null = null;
  onclose: ((event: { code?: number; reason?: string }) => void) | null = null;
  sent: Record<string, unknown>[] = [];
  closed = false;

  constructor(readonly url: string) {}

  send(data: string) {
    if (this.closed) throw new Error('send on a closed socket');
    this.sent.push(JSON.parse(data));
  }

  // Like the real one: close() returns at once and onclose comes later, if at all.
  close() {
    this.closed = true;
  }

  receive(message: unknown) {
    this.onmessage?.({ data: typeof message === 'string' ? message : JSON.stringify(message) });
  }

  /** The connection ended, for a reason the app did not choose. */
  end(code: number) {
    this.closed = true;
    this.onclose?.({ code });
  }

  sentOfType(type: string) {
    return this.sent.filter((m) => m.type === type);
  }
}

export function golden(name: string, changes: object = {}): Record<string, unknown> {
  const file = join(__dirname, '../../../fixtures/protocol', `${name}.json`);
  return { ...JSON.parse(readFileSync(file, 'utf8')), ...changes };
}
