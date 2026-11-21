import { afterEach, describe, expect, it, vi } from 'vitest';
import { START_MS, pacing, paceFrames, stopPacing } from './framePacing';

// The background's frames leave the page room only while a call starts: a
// slower picture for the whole call, on a computer without a graphics card, is
// not worth it.

describe('frame pacing', () => {
  afterEach(() => {
    stopPacing();
    vi.useRealTimers();
  });

  it('is off until a start asks for it', () => {
    expect(pacing()).toBe(false);
  });

  it('lasts a few seconds at most, then the frames go at full rate', () => {
    vi.useFakeTimers();
    paceFrames();
    expect(pacing()).toBe(true);
    vi.advanceTimersByTime(START_MS - 100);
    expect(pacing()).toBe(true);
    vi.advanceTimersByTime(200);
    expect(pacing()).toBe(false);
  });

  it('ends as soon as the call has started', () => {
    paceFrames();
    stopPacing();
    expect(pacing()).toBe(false);
  });

  it('is not shortened by a second, shorter ask', () => {
    vi.useFakeTimers();
    paceFrames(5_000);
    paceFrames(1_000);
    vi.advanceTimersByTime(2_000);
    expect(pacing()).toBe(true);
  });
});
