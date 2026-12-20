import { formatAge, formatClearance, formatHeading, formatServerTime } from './format';

test('heading', () => {
  expect(formatHeading(null)).toBe('unknown');
  expect(formatHeading(0)).toBe('000°');
  expect(formatHeading(72.5)).toBe('073°');
  expect(formatHeading(359.9)).toBe('000°');
});

test('clearance', () => {
  expect(formatClearance(null)).toBe('unknown');
  expect(formatClearance(-2)).toBe('-2.0 m');
  expect(formatClearance(39.99)).toBe('40.0 m');
  expect(formatClearance(-0.01)).toBe('0.0 m');
});

test('age', () => {
  expect(formatAge(null)).toBe('—');
  expect(formatAge(400)).toBe('under 1 s');
  expect(formatAge(14_900)).toBe('14 s');
  expect(formatAge(125_000)).toBe('2 min 5 s');
});

test('server time is shown in the time zone of the phone and says whose clock it is', () => {
  const local = new Date('2026-12-19T15:04:05.123Z');
  const clock = [local.getHours(), local.getMinutes(), local.getSeconds()].map((n) => String(n).padStart(2, '0'));
  expect(formatServerTime('2026-12-19T15:04:05.123Z')).toBe(`at ${clock.join(':')} (server)`);
});
