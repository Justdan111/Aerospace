// The messages of SPEC §6, exactly as they are on the wire.

export const PROTOCOL_VERSION = 1;

export const VEHICLE_STATES = ['INSIDE', 'WARNING', 'BREACH', 'UNKNOWN'] as const;
export type VehicleState = (typeof VEHICLE_STATES)[number];

/** [latitude, longitude] */
export type LatLon = readonly [number, number];

export type Fence = {
  name: string;
  inclusion: LatLon[];
  exclusion: LatLon[][];
  alt_max_m: number;
  alt_min_m: number | null;
  warn_margin_m: number;
  hysteresis_m: number;
  clear_ticks: number;
  unknown_clear_ticks: number;
};

export type Hello = {
  type: 'hello';
  instance_id: string;
  server_time: string;
  tick_hz: number;
  fence: Fence;
  latest_alert_seq: number;
  state: VehicleState;
};

export type Telemetry = {
  type: 'telemetry';
  drone_id: string;
  lat: number;
  lon: number;
  rel_alt_m: number;
  vn_mps: number;
  ve_mps: number;
  /** Positive is down. */
  vd_mps: number;
  /** null means unknown. It must never be shown as 0, which is north. */
  heading_deg: number | null;
  fix: number;
  sats: number;
  state: VehicleState;
  reasons: string[];
  /** null while UNKNOWN. 0 would mean "exactly on the boundary". */
  clearance_m: number | null;
  t_boot_ms: number;
  seq_tel: number;
};

export type Alert = {
  type: 'alert';
  seq: number;
  drone_id: string;
  from: VehicleState;
  to: VehicleState;
  reasons: string[];
  clearance_m: number | null;
  lat: number;
  lon: number;
  rel_alt_m: number;
  t_boot_ms: number;
  /** When it happened, on the server's clock. For showing only: never compare it with the phone's. */
  server_time: string;
  /** true when alerts before this one are lost for good. */
  gap: boolean;
};

export type Heartbeat = { type: 'heartbeat'; server_time: string; latest_alert_seq: number };
export type Pong = { type: 'pong'; client_time: number; server_time: string };
export type ServerError = { type: 'error'; code: string; message: string };

export type ServerMessage = Hello | Telemetry | Alert | Heartbeat | Pong | ServerError;

export const encodePing = (clientTime: number) =>
  JSON.stringify({ v: PROTOCOL_VERSION, type: 'ping', client_time: clientTime });

export const encodeResume = (instanceId: string, lastAlertSeq: number) =>
  JSON.stringify({
    v: PROTOCOL_VERSION,
    type: 'resume',
    instance_id: instanceId,
    last_alert_seq: lastAlertSeq,
  });
