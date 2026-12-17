import { describe, expect, it } from 'vitest';
import { humanSize } from './size';

describe('humanSize', () => {
  it('reads as a person would say it', () => {
    expect(humanSize(512)).toBe('512 B');
    expect(humanSize(2048)).toBe('2 KB');
    expect(humanSize(1.5 * 1024 * 1024)).toBe('1.5 MB');
    expect(humanSize(16 * 1024 * 1024)).toBe('16 MB');
    expect(humanSize(40 * 1024 * 1024 + 1)).toBe('40 MB');
  });
});
