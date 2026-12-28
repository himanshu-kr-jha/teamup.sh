import { describe, expect, it } from 'vitest';
import { nameBesideLogo } from './brandMarkRules';

// The organization's mark in the header and the sidebar: a logo that is
// already a wordmark (wide) carries the name, so the name is not written again
// beside it, where it crowded the phone's header and was cut short in the
// sidebar (review of 28 December 2026).

describe('nameBesideLogo', () => {
  it('writes the name beside a square or nearly square logo', () => {
    expect(nameBesideLogo(1)).toBe(true);
    expect(nameBesideLogo(1.5)).toBe(true);
  });
  it('leaves the name to a wide logo, which is a wordmark', () => {
    expect(nameBesideLogo(2)).toBe(false);
    expect(nameBesideLogo(4)).toBe(false);
  });
  it('writes the name while the logo has not loaded yet', () => {
    expect(nameBesideLogo(undefined)).toBe(true);
    expect(nameBesideLogo(NaN)).toBe(true);
  });
});
