import { describe, expect, it } from 'vitest';
import { SWIPE_TIP, markSwipeTipSeen, swipeTipDue } from './swipeTip';

// The PhoneMail board's one-time tip about swiping rows.
describe('the swipe tip', () => {
  it('is due once, until it has been shown', () => {
    const kept = new Map<string, string>();
    const storage = { getItem: (k: string) => kept.get(k) ?? null, setItem: (k: string, v: string) => void kept.set(k, v) };
    expect(swipeTipDue(storage)).toBe(true);
    markSwipeTipSeen(storage);
    expect(swipeTipDue(storage)).toBe(false);
    expect(SWIPE_TIP).toBe('Tip: swipe left to archive, right to mark read');
  });

  it('is not shown where storage cannot be read, so it does not come back on every visit', () => {
    expect(swipeTipDue(null)).toBe(false);
    expect(swipeTipDue({ getItem: () => { throw new Error('blocked'); } })).toBe(false);
  });
});
