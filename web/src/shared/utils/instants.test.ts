import { describe, expect, it } from 'vitest';
import { byInstantThenId, compareInstants } from './instants';

describe('compareInstants', () => {
  it('orders moments inside one millisecond by the microseconds', () => {
    // Three messages forwarded together, as the server wrote them.
    const second = '2026-12-30T09:21:59.00822Z';
    const file = '2026-12-30T09:21:59.008618Z';
    expect(compareInstants(second, file)).toBeLessThan(0);
    expect(compareInstants(file, second)).toBeGreaterThan(0);
  });

  it('reads fractions of any length and any zone', () => {
    expect(compareInstants('2026-12-30T09:21:59.1Z', '2026-12-30T09:21:59.12Z')).toBeLessThan(0);
    expect(compareInstants('2026-12-30T09:21:59Z', '2026-12-30T09:21:59.000001Z')).toBeLessThan(0);
    expect(compareInstants('2026-12-30T14:51:59.5+05:30', '2026-12-30T09:21:59.5Z')).toBe(0);
    expect(compareInstants('2026-12-30T09:22:00Z', '2026-12-30T09:21:59.999999Z')).toBeGreaterThan(0);
  });

  it('puts what does not parse first', () => {
    expect(compareInstants(undefined, '2026-12-30T09:21:59Z')).toBeLessThan(0);
  });
});

describe('byInstantThenId', () => {
  it('keeps messages written in the same millisecond in the order they were written, whatever their ids', () => {
    const rows = [
      { id: 'a-file', createdAt: '2026-12-30T09:21:59.008618Z' },
      { id: 'z-second', createdAt: '2026-12-30T09:21:59.00822Z' },
      { id: 'm-first', createdAt: '2026-12-30T09:21:59.007475Z' },
    ];
    expect([...rows].sort(byInstantThenId).map((r) => r.id)).toEqual(['m-first', 'z-second', 'a-file']);
  });

  it('settles the very same instant by id', () => {
    const rows = [
      { id: 'b', createdAt: '2026-12-30T09:21:59.008618Z' },
      { id: 'a', createdAt: '2026-12-30T09:21:59.008618Z' },
    ];
    expect([...rows].sort(byInstantThenId).map((r) => r.id)).toEqual(['a', 'b']);
  });
});
