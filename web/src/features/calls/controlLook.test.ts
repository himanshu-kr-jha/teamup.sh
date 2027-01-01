import { describe, expect, it } from 'vitest';
import { controlClass } from './controlLook';

// Round one, ticket 09: one control bar under the call. Every button in it is
// the same round shape, big enough for a finger, and its colour says its state
// together with its label and icon, never alone.

describe('a button in the call control bar', () => {
  it('is round and at least 44 px, from the library tokens', () => {
    const normal = controlClass('normal');
    expect(normal).toMatch(/\brounded-full\b/);
    expect(normal).toMatch(/\bsize-12\b/);
    expect(normal).toMatch(/\bbg-secondary\b/);
    expect(normal).not.toMatch(/(red|amber|green|gray|slate)-\d/);
  });

  it('turns a soft red when the camera or microphone is off', () => {
    expect(controlClass('off')).toMatch(/\bbg-destructive-subtle\b/);
    expect(controlClass('off')).toMatch(/\btext-destructive-subtle-foreground\b/);
  });

  it('is Pine while it is doing something for everyone, like sharing the screen', () => {
    expect(controlClass('active')).toMatch(/\bbg-primary\b/);
    expect(controlClass('active')).toMatch(/\btext-primary-foreground\b/);
  });

  it('is amber while your hand is up', () => {
    expect(controlClass('raised')).toMatch(/\bbg-warning-subtle\b/);
    expect(controlClass('raised')).toMatch(/\btext-warning-subtle-foreground\b/);
  });

  it('makes Leave a wide red pill, apart from the rest', () => {
    const leave = controlClass('leave');
    expect(leave).toMatch(/\bbg-destructive\b/);
    expect(leave).toMatch(/\btext-destructive-foreground\b/);
    expect(leave).toMatch(/\bw-16\b/);
    expect(leave).toMatch(/\bh-12\b/);
  });

  it('keeps the same shape in every state, so nothing jumps when it changes', () => {
    for (const tone of ['normal', 'off', 'active', 'raised'] as const) {
      expect(controlClass(tone)).toMatch(/\bsize-12\b/);
    }
  });
});
