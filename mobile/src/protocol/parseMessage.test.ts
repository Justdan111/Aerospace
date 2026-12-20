import { readdirSync, readFileSync } from 'fs';
import { join } from 'path';

import { encodePing, encodeResume } from './messages';
import { parseMessage } from './parseMessage';

// The same files the Go tests compare the server's output with.
const dir = join(__dirname, '../../../fixtures/protocol');
const golden = (name: string) => readFileSync(join(dir, `${name}.json`), 'utf8');
const change = (name: string, changes: object) =>
  JSON.stringify({ ...JSON.parse(golden(name)), ...changes });

const clientMessages = ['ping', 'resume'];
const serverFixtures = readdirSync(dir)
  .map((file) => file.replace('.json', ''))
  .filter((name) => !clientMessages.includes(name));

test.each(serverFixtures)('golden fixture %s is read without loss', (name) => {
  const result = parseMessage(golden(name));
  const { v, ...fields } = JSON.parse(golden(name));
  expect(v).toBe(1);
  const want = fields.type === 'alert' ? { gap: false, ...fields } : fields;
  expect(result).toEqual({ kind: 'message', message: want });
});

test('what the app sends matches the golden fixtures', () => {
  expect(JSON.parse(encodePing(1797692645123))).toEqual(JSON.parse(golden('ping')));
  expect(JSON.parse(encodeResume('TESTINSTANCE', 3))).toEqual(JSON.parse(golden('resume')));
});

test('unknown type and newer version are ignored, not errors', () => {
  expect(parseMessage('{"v":1,"type":"weather","wind":3}').kind).toBe('ignored');
  expect(parseMessage(change('telemetry', { v: 2 })).kind).toBe('ignored');
  expect(parseMessage('{"v":1,"type":"constructor"}').kind).toBe('ignored');
});

test.each<[string, unknown]>([
  ['not JSON', 'hello?'],
  ['empty', ''],
  ['undefined', undefined],
  ['binary data', new ArrayBuffer(4)],
  ['JSON null', 'null'],
  ['JSON array', '[]'],
  ['JSON number', '5'],
  ['no version', '{"type":"pong"}'],
  ['no type', '{"v":1}'],
  ['state not known', change('telemetry', { state: 'FINE' })],
  ['state missing', change('telemetry', { state: undefined })],
  ['latitude as text', change('telemetry', { lat: '9.07' })],
  ['latitude out of range', change('telemetry', { lat: 91 })],
  ['longitude out of range', change('telemetry', { lon: -181 })],
  ['number too big for a double', golden('telemetry').replace('9.0774', '1e999')],
  ['heading missing is not the same as null', change('telemetry', { heading_deg: undefined })],
  ['heading out of range', change('telemetry', { heading_deg: 360.5 })],
  ['clearance missing', change('telemetry', { clearance_m: undefined })],
  ['reasons null', change('telemetry', { reasons: null })],
  ['reason not text', change('telemetry', { reasons: [1] })],
  ['alert number negative', change('alert', { seq: -1 })],
  ['alert number not whole', change('alert', { seq: 1.5 })],
  ['alert without a time', change('alert', { server_time: undefined })],
  ['alert time not a time', change('alert', { server_time: 'noon' })],
  ['gap not a boolean', change('alert', { gap: 'yes' })],
  ['fence null', change('hello', { fence: null })],
  ['fence with two corners', change('hello', { fence: { ...JSON.parse(golden('hello')).fence, inclusion: [[1, 2], [3, 4]] } })],
  ['fence corner with one number', change('hello', { fence: { ...JSON.parse(golden('hello')).fence, inclusion: [[1], [3, 4], [5, 6]] } })],
  ['exclusion not a list', change('hello', { fence: { ...JSON.parse(golden('hello')).fence, exclusion: null } })],
  ['instance id empty', change('hello', { instance_id: '' })],
])('rejects without throwing: %s', (_, raw) => {
  expect(parseMessage(raw).kind).toBe('invalid');
});
