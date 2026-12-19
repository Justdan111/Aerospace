import { encodePing, encodeResume, type ServerMessage } from '../protocol/messages';
import { parseMessage } from '../protocol/parseMessage';
import { backoffDelay } from './backoff';

export const PING_EVERY_MS = 5_000;
/** Silence after which nothing on screen may be trusted any more. */
export const STALE_AFTER_MS = 12_000;
/** How much longer a silent socket may recover before it is replaced. */
export const STALE_GRACE_MS = 3_000;
/** How long an attempt may take before hello. Without it, one can hang for a minute. */
export const HELLO_TIMEOUT_MS = 10_000;

export type Phase =
  | 'idle' // not running: not started yet, or the app is in the background
  | 'connecting' // first attempt
  | 'live' // hello received and messages coming in
  | 'stale' // the socket looks open but nothing comes out of it
  | 'reconnecting' // lost, waiting or trying again
  | 'offline'; // the phone says it has no network (it still tries)

export type ConnectionStatus = {
  phase: Phase;
  /** Failed attempts since the last hello. */
  attempt: number;
  lastCloseCode: number | null;
};

/**
 * The part of WebSocket that is used here, so that tests can pass a fake. The events are
 * `any` because the DOM and React Native describe them differently; parseMessage checks
 * the data anyway.
 */
export type Socket = {
  onmessage: ((event: any) => void) | null;
  onclose: ((event: any) => void) | null;
  send(data: string): void;
  close(): void;
};

type Timer = ReturnType<typeof setTimeout>;

type Deps = {
  createSocket(url: string): Socket;
  random(): number;
  /** Milliseconds on a clock that never jumps. */
  now(): number;
  onStatus(status: ConnectionStatus): void;
  /** Called for hello and for everything after it. */
  onMessage(message: ServerMessage): void;
  log(text: string): void;
};

/**
 * Keeps one connection to the server alive. Plain TypeScript: it knows nothing about
 * React, AppState or NetInfo; those are told to it through setAppActive and setOnline.
 */
export class ConnectionManager {
  status: ConnectionStatus = { phase: 'idle', attempt: 0, lastCloseCode: null };

  private url: string | null = null;
  private socket: Socket | null = null;
  /**
   * Goes up every time a socket is opened or given up. Each socket's handlers remember
   * the number they were made with, and do nothing once it is out of date.
   */
  private generation = 0;

  private appActive = true;
  private online = true;
  private failed = false; // has anything gone wrong since the last fresh start?

  private instanceId: string | null = null;
  private lastAlertSeq = 0;

  private retryTimer: Timer | undefined;
  private silenceTimer: Timer | undefined; // hello timeout, then stale, then give up
  private pingTimer: Timer | undefined;
  private readonly logged = new Set<string>();

  constructor(private readonly deps: Deps) {}

  /** Connects to url. Also used to switch to another server. */
  start(url: string) {
    if (url !== this.url) {
      this.instanceId = null;
      this.lastAlertSeq = 0;
    }
    this.url = url;
    this.freshStart();
  }

  /** The app came to the front (true) or went to the background (false). */
  setAppActive(active: boolean) {
    if (active === this.appActive) return;
    this.appActive = active;
    if (active) {
      this.freshStart();
    } else {
      this.drop();
      this.setPhase('idle');
    }
  }

  /**
   * What the phone believes about its network. Losing it is shown at once, but it is
   * only a hint: attempts go on, because the phone can be wrong (a laptop on the
   * phone's own hotspot can be reached while the phone has no network itself).
   */
  setOnline(online: boolean) {
    if (online === this.online) return;
    this.online = online;
    if (!this.running()) return;
    if (!online) {
      this.status = { ...this.status, attempt: 0 };
      this.lost();
    } else if (this.status.phase !== 'live') {
      this.status = { ...this.status, attempt: 0 };
      this.connect(); // do not sit out the backoff
    }
  }

  private running() {
    return this.url !== null && this.appActive;
  }

  private freshStart() {
    if (!this.running()) return;
    this.failed = false;
    this.status = { ...this.status, attempt: 0 };
    this.connect();
  }

  private connect() {
    this.drop();
    const generation = this.generation;
    this.setPhase(!this.online ? 'offline' : this.failed ? 'reconnecting' : 'connecting');

    let socket: Socket;
    try {
      socket = this.deps.createSocket(this.url!);
    } catch (error) {
      this.logOnce(`could not open ${this.url}: ${error}`);
      this.lost();
      return;
    }
    this.socket = socket;
    socket.onmessage = (event) => {
      if (generation === this.generation) this.receive(event.data);
    };
    socket.onclose = (event) => {
      if (generation === this.generation) this.closed(event.code ?? 1006);
    };
    this.silenceTimer = setTimeout(() => this.lost(), HELLO_TIMEOUT_MS);
  }

  /** Lets go of the current socket and every timer. Safe to call at any time. */
  private drop() {
    this.generation++; // from here on the old handlers are deaf
    clearTimeout(this.retryTimer);
    clearTimeout(this.silenceTimer);
    clearInterval(this.pingTimer);
    this.socket?.close();
    this.socket = null;
  }

  private closed(code: number) {
    // Every code means the same thing: come back and resume (SPEC §6). These two also
    // mean the server objected to what we sent.
    if (code === 1008 || code === 1009) this.deps.log(`closed with ${code}: our fault?`);
    this.status = { ...this.status, lastCloseCode: code };
    this.lost();
  }

  private lost() {
    this.drop();
    this.failed = true;
    const delay = backoffDelay(this.status.attempt, this.deps.random);
    this.status = { ...this.status, attempt: this.status.attempt + 1 };
    this.setPhase(this.online ? 'reconnecting' : 'offline');
    this.retryTimer = setTimeout(() => this.connect(), delay);
  }

  private receive(data: unknown) {
    const result = parseMessage(data);
    if (result.kind !== 'message') {
      this.logOnce(`${result.kind} message: ${result.reason}`);
      return;
    }
    const { message } = result;
    const live = this.status.phase === 'live' || this.status.phase === 'stale';
    if (message.type === 'hello') {
      this.welcome(message.instance_id);
    } else if (!live) {
      return; // hello comes first; without it we do not know which instance this is
    }
    this.listenForSilence();
    if (message.type === 'alert') this.lastAlertSeq = Math.max(this.lastAlertSeq, message.seq);
    // Only when it changed: this runs for every message, and status is not news then.
    if (message.type === 'hello' || this.status.phase !== 'live') this.setPhase('live');
    this.deps.onMessage(message);
  }

  private welcome(instanceId: string) {
    if (instanceId !== this.instanceId) {
      // Alert numbers start again in a new instance, so an old one means nothing there.
      this.instanceId = instanceId;
      this.lastAlertSeq = 0;
    }
    this.status = { ...this.status, attempt: 0, lastCloseCode: null };
    this.socket!.send(encodeResume(instanceId, this.lastAlertSeq));
    clearInterval(this.pingTimer);
    this.pingTimer = setInterval(
      () => this.socket?.send(encodePing(Math.round(this.deps.now()))),
      PING_EVERY_MS,
    );
  }

  private listenForSilence() {
    clearTimeout(this.silenceTimer);
    this.silenceTimer = setTimeout(() => {
      this.setPhase('stale');
      this.silenceTimer = setTimeout(() => this.lost(), STALE_GRACE_MS);
    }, STALE_AFTER_MS);
  }

  private setPhase(phase: Phase) {
    this.status = { ...this.status, phase };
    this.deps.onStatus(this.status);
  }

  private logOnce(text: string) {
    if (this.logged.has(text)) return;
    this.logged.add(text);
    this.deps.log(text);
  }
}
