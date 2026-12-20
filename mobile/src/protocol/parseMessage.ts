import {
  PROTOCOL_VERSION,
  VEHICLE_STATES,
  type Fence,
  type LatLon,
  type ServerMessage,
  type VehicleState,
} from './messages';

export type ParseResult =
  | { kind: 'message'; message: ServerMessage }
  /** Fine, but not for us: a type or version this app does not know (SPEC §6). */
  | { kind: 'ignored'; reason: string }
  /** Broken. Nothing in it is used. */
  | { kind: 'invalid'; reason: string };

type Json = Record<string, unknown>;

/** Thrown by the field readers below and caught in parseMessage. */
class BadField extends Error {}

function isObject(value: unknown): value is Json {
  return typeof value === 'object' && value !== null && !Array.isArray(value);
}

function text(o: Json, key: string): string {
  const value = o[key];
  if (typeof value !== 'string' || value === '') throw new BadField(key);
  return value;
}

function time(o: Json, key: string): string {
  const value = text(o, key);
  if (Number.isNaN(Date.parse(value))) throw new BadField(key);
  return value;
}

function num(o: Json, key: string, min = -Infinity, max = Infinity): number {
  const value = o[key];
  // isFinite also turns down the Infinity that JSON.parse makes of 1e999.
  if (typeof value !== 'number' || !Number.isFinite(value) || value < min || value > max) {
    throw new BadField(key);
  }
  return value;
}

function count(o: Json, key: string): number {
  const value = num(o, key, 0);
  if (!Number.isSafeInteger(value)) throw new BadField(key);
  return value;
}

/** null is a value here, "unknown". A missing field is still an error. */
function numOrNull(o: Json, key: string, min?: number, max?: number): number | null {
  return o[key] === null ? null : num(o, key, min, max);
}

function list(o: Json, key: string): unknown[] {
  const value = o[key];
  if (!Array.isArray(value)) throw new BadField(key);
  return value;
}

function state(o: Json, key: string): VehicleState {
  const found = VEHICLE_STATES.find((s) => s === o[key]);
  if (!found) throw new BadField(key);
  return found;
}

function reasons(o: Json): string[] {
  // Any text is allowed, so that a newer server may add a reason.
  return list(o, 'reasons').map((reason) => {
    if (typeof reason !== 'string') throw new BadField('reasons');
    return reason;
  });
}

const position = (o: Json) => ({ lat: num(o, 'lat', -90, 90), lon: num(o, 'lon', -180, 180) });

function ring(value: unknown): LatLon[] {
  if (!Array.isArray(value) || value.length < 3) throw new BadField('fence polygon');
  return value.map((corner) => {
    if (!Array.isArray(corner) || corner.length !== 2) throw new BadField('fence corner');
    const { lat, lon } = position({ lat: corner[0], lon: corner[1] });
    return [lat, lon] as const;
  });
}

function fence(value: unknown): Fence {
  if (!isObject(value)) throw new BadField('fence');
  return {
    name: text(value, 'name'),
    inclusion: ring(value.inclusion),
    exclusion: list(value, 'exclusion').map(ring),
    alt_max_m: num(value, 'alt_max_m'),
    alt_min_m: numOrNull(value, 'alt_min_m'),
    warn_margin_m: num(value, 'warn_margin_m'),
    hysteresis_m: num(value, 'hysteresis_m'),
    clear_ticks: count(value, 'clear_ticks'),
    unknown_clear_ticks: count(value, 'unknown_clear_ticks'),
  };
}

function read(type: string, o: Json): ServerMessage | null {
  switch (type) {
    case 'hello':
      return {
        type,
        instance_id: text(o, 'instance_id'),
        server_time: text(o, 'server_time'),
        tick_hz: num(o, 'tick_hz', 0),
        fence: fence(o.fence),
        latest_alert_seq: count(o, 'latest_alert_seq'),
        state: state(o, 'state'),
      };
    case 'telemetry':
      return {
        type,
        drone_id: text(o, 'drone_id'),
        ...position(o),
        rel_alt_m: num(o, 'rel_alt_m'),
        vn_mps: num(o, 'vn_mps'),
        ve_mps: num(o, 've_mps'),
        vd_mps: num(o, 'vd_mps'),
        heading_deg: numOrNull(o, 'heading_deg', 0, 360),
        fix: count(o, 'fix'),
        sats: count(o, 'sats'),
        state: state(o, 'state'),
        reasons: reasons(o),
        clearance_m: numOrNull(o, 'clearance_m'),
        t_boot_ms: count(o, 't_boot_ms'),
        seq_tel: count(o, 'seq_tel'),
      };
    case 'alert':
      if (o.gap !== undefined && typeof o.gap !== 'boolean') throw new BadField('gap');
      return {
        type,
        seq: count(o, 'seq'),
        drone_id: text(o, 'drone_id'),
        from: state(o, 'from'),
        to: state(o, 'to'),
        reasons: reasons(o),
        clearance_m: numOrNull(o, 'clearance_m'),
        ...position(o),
        rel_alt_m: num(o, 'rel_alt_m'),
        t_boot_ms: count(o, 't_boot_ms'),
        server_time: time(o, 'server_time'),
        gap: o.gap === true,
      };
    case 'heartbeat':
      return {
        type,
        server_time: text(o, 'server_time'),
        latest_alert_seq: count(o, 'latest_alert_seq'),
      };
    case 'pong':
      return { type, client_time: num(o, 'client_time'), server_time: text(o, 'server_time') };
    case 'error':
      return { type, code: text(o, 'code'), message: text(o, 'message') };
    default:
      return null;
  }
}

/** Turns whatever came over the socket into a typed message. Never throws. */
export function parseMessage(raw: unknown): ParseResult {
  if (typeof raw !== 'string') return { kind: 'invalid', reason: 'not text' };
  let value: unknown;
  try {
    value = JSON.parse(raw);
  } catch {
    return { kind: 'invalid', reason: 'not JSON' };
  }
  if (!isObject(value) || typeof value.v !== 'number' || typeof value.type !== 'string') {
    return { kind: 'invalid', reason: 'no version or type' };
  }
  if (value.v !== PROTOCOL_VERSION) return { kind: 'ignored', reason: `version ${value.v}` };
  try {
    const message = read(value.type, value);
    return message
      ? { kind: 'message', message }
      : { kind: 'ignored', reason: `type ${value.type}` };
  } catch (error) {
    if (error instanceof BadField) {
      return { kind: 'invalid', reason: `${value.type}: ${error.message}` };
    }
    throw error;
  }
}
