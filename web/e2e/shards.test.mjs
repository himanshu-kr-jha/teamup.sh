import { describe, expect, it } from 'vitest';
import { split, specFiles, timesFor } from './shards.mjs';

describe('splitting the browser tests into even parts', () => {
  it('keeps every file once, in order, and the longest part as short as the files allow', () => {
    const files = ['a', 'b', 'c', 'd', 'e'];
    const seconds = { a: 10, b: 10, c: 40, d: 10, e: 10 };
    const parts = split(files, seconds, 3);
    expect(parts.flat()).toEqual(files);
    expect(Math.max(...parts.map((p) => p.reduce((s, f) => s + seconds[f], 0)))).toBe(40);
  });

  it('never leaves a part empty while there are files for it', () => {
    const files = ['a', 'b', 'c', 'd'];
    const parts = split(files, { a: 1, b: 1, c: 1, d: 100 }, 4);
    expect(parts.map((p) => p.length)).toEqual([1, 1, 1, 1]);
  });

  it('gives more parts than files empty parts at the end', () => {
    const parts = split(['a', 'b'], { a: 5, b: 5 }, 3);
    expect(parts).toEqual([['a'], ['b'], []]);
  });

  it('counts a file CI has not timed yet as the median file', () => {
    expect(timesFor(['new', 'x'], { x: 9, y: 1, z: 30 })).toEqual({ new: 9, x: 9 });
  });

  it('puts every spec in this folder into the eight CI parts exactly once', async () => {
    const { readFileSync } = await import('node:fs');
    const files = specFiles();
    const known = JSON.parse(readFileSync(new URL('./shard-times.json', import.meta.url), 'utf8'));
    expect(split(files, timesFor(files, known), 8).flat()).toEqual(files);
  });
});
