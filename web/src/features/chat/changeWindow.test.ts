import { describe, expect, it } from 'vitest';
import { CHANGE_WINDOW_MS, changeTimeLeft } from './changeWindow';

describe('the time to change a message', () => {
  const sent = '2026-11-29T10:00:00Z';
  const at = (seconds: number) => Date.parse(sent) + seconds * 1000;

  it('is three minutes from sending', () => {
    expect(CHANGE_WINDOW_MS).toBe(180_000);
    expect(changeTimeLeft(sent, at(0))).toBe(180_000);
    expect(changeTimeLeft(sent, at(179))).toBe(1_000);
  });

  it('is gone after that, and for a time it cannot read', () => {
    expect(changeTimeLeft(sent, at(180))).toBe(0);
    expect(changeTimeLeft(sent, at(600))).toBe(0);
    expect(changeTimeLeft('not a time', at(0))).toBe(0);
  });
});
