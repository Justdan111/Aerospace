import { backoffDelay, BACKOFF_CAP_MS } from './backoff';

test('the ceiling doubles and then stays at the cap', () => {
  const longest = [0, 1, 2, 3, 4, 5, 50, 5000].map((attempt) => backoffDelay(attempt, () => 1));
  expect(longest).toEqual([1000, 2000, 4000, 8000, 15000, 15000, 15000, 15000]);
  expect(BACKOFF_CAP_MS).toBe(15000);
});

test('full jitter: anywhere from zero to the ceiling', () => {
  expect(backoffDelay(3, () => 0)).toBe(0);
  expect(backoffDelay(3, () => 0.5)).toBe(4000);
});
