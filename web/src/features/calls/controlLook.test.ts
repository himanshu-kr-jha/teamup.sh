import { describe, expect, it } from 'vitest';
import { buttonVariants } from '@teamup/ui/button';
import { cn } from '@teamup/ui/cn';
import { DEVICE_MENU_CLASS, NAME_CHIP, controlClass, tileFrameClass } from './controlLook';

// Round one, ticket 09, now as the Call boards draw it: one control bar under the call. Every button in it is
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
    expect(leave).toMatch(/\bw-\[72px\]/);
    expect(leave).toMatch(/\bh-12\b/);
  });

  it('keeps the same shape in every state, so nothing jumps when it changes', () => {
    for (const tone of ['normal', 'off', 'active', 'raised'] as const) {
      expect(controlClass(tone)).toMatch(/\bsize-12\b/);
    }
  });
});

describe('a control under the pointer', () => {
  // The call is always drawn dark, and the library's quiet button turns grey under
  // the pointer in the dark: a microphone that is off, a raised hand or a shared
  // screen went grey while the mouse was on it, just after being pressed.
  it('keeps the colour of its state in the dark call, as the library button merges it', () => {
    const shown = (tone: Parameters<typeof controlClass>[0]) => cn(buttonVariants({ variant: 'secondary' }), controlClass(tone)).split(' ');
    for (const [tone, colour] of [
      ['off', 'bg-destructive-subtle/80'],
      ['active', 'bg-primary/90'],
      ['raised', 'bg-warning-subtle/80'],
    ] as const) {
      expect(shown(tone)).not.toContain('dark:hover:bg-accent');
      expect(shown(tone)).toContain(`dark:hover:${colour}`);
    }
  });
});

describe('the chevron for choosing a microphone or camera', () => {
  it('is narrow under a mouse but a full 44 px wide under a finger, on a tablet too', () => {
    expect(DEVICE_MENU_CLASS).toMatch(/!h-12\b/);
    expect(DEVICE_MENU_CLASS).toMatch(/!w-7\b/);
    expect(DEVICE_MENU_CLASS).toMatch(/coarse:!w-11\b/);
  });
});

describe('a tile in the call', () => {
  it('is a rounded dark card, outlined in Pine while its person speaks', () => {
    const quiet = tileFrameClass({ speaking: false, presenting: false });
    expect(quiet).toMatch(/\brounded-\[14px\]/);
    expect(quiet).toMatch(/\bbg-call-tile\b/);
    expect(quiet).not.toMatch(/ring-primary/);
    const speaking = tileFrameClass({ speaking: true, presenting: false });
    expect(speaking).toMatch(/\bring-\[3px\]/);
    expect(speaking).toMatch(/\bring-primary\b/);
    expect(speaking).not.toMatch(/green-\d/);
  });

  it('does not outline a shared screen, which is not a person talking', () => {
    expect(tileFrameClass({ speaking: true, presenting: true })).not.toMatch(/ring-primary/);
  });

  it('puts the name on a small dark chip, readable over any video', () => {
    const chip = NAME_CHIP;
    expect(chip).toMatch(/\brounded-lg\b/);
    expect(chip).toMatch(/\bbg-call-chip\/70\b/);
    expect(chip).toMatch(/\btext-foreground\b/);
    expect(chip).not.toMatch(/gradient/);
  });
});
