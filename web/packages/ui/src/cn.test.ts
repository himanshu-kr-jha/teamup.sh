import { describe, expect, it } from 'vitest';
import { cn } from './cn';
import { SHADOWS, TEXT_SIZES } from '../tailwind-preset';

describe('cn', () => {
  it.each([...TEXT_SIZES, 'tiny'])('keeps text-%s beside a text colour', (size) => {
    expect(cn(`text-${size}`, 'text-primary')).toBe(`text-${size} text-primary`);
  });

  it('lets a later text size win', () => {
    expect(cn('text-caption', 'text-body')).toBe('text-body');
    expect(cn('text-sm', 'text-small')).toBe('text-small');
  });

  it.each(SHADOWS)('treats shadow-%s as a shadow', (shadow) => {
    expect(cn('shadow-sm', `shadow-${shadow}`)).toBe(`shadow-${shadow}`);
  });
});
