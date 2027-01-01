import { describe, expect, it } from 'vitest';
import { createMissedCalls, MISSED_FRESH_MS } from './missedCalls';

describe('missed calls', () => {
  it('gives the conversation of a call that did not happen, once', () => {
    const missed = createMissedCalls(() => 0);
    missed.note('call-1', 'chat-1');
    expect(missed.take('call-1')).toBe('chat-1');
    expect(missed.take('call-1')).toBeUndefined();
  });

  it('knows nothing of a call it was not told about', () => {
    expect(createMissedCalls(() => 0).take('call-9')).toBeUndefined();
  });

  it('forgets a call after a while, so an old one opened from a list just says it ended', () => {
    let t = 0;
    const missed = createMissedCalls(() => t);
    missed.note('call-1', 'chat-1');
    t = MISSED_FRESH_MS + 1;
    expect(missed.take('call-1')).toBeUndefined();
  });

  it('keeps the latest word when told twice', () => {
    const missed = createMissedCalls(() => 0);
    missed.note('call-1', 'chat-1');
    missed.note('call-1', 'chat-2');
    expect(missed.take('call-1')).toBe('chat-2');
  });

  it('keeps only the most recent few', () => {
    const missed = createMissedCalls(() => 0);
    for (let i = 0; i < 25; i++) missed.note(`call-${i}`, `chat-${i}`);
    expect(missed.take('call-0')).toBeUndefined();
    expect(missed.take('call-24')).toBe('chat-24');
  });
});
