/**
 * The look of a button in the call's control bar (round one, ticket 09).
 *
 * Every button there is the same 48 px circle, so the bar reads as one row and
 * a finger can hit any of them. The colour follows the state, always together
 * with the button's own label and icon, never in place of them.
 */
export type ControlTone = 'normal' | 'off' | 'active' | 'raised' | 'leave';

const BASE =
  'rounded-full shadow-none focus-visible:ring-offset-background [&_svg]:size-5 disabled:opacity-50';

const TONES: Record<ControlTone, string> = {
  // On and quiet: a microphone that is on, a chat that is closed.
  normal: 'size-12 bg-secondary text-foreground hover:bg-accent',
  // A camera or microphone that is off: nobody sees or hears you.
  off: 'size-12 bg-destructive-subtle text-destructive-subtle-foreground hover:bg-destructive-subtle/80',
  // Doing something everyone can see: sharing your screen, the chat open.
  active: 'size-12 bg-primary text-primary-foreground hover:bg-primary/90',
  // Your hand is up.
  raised: 'size-12 bg-warning-subtle text-warning-subtle-foreground hover:bg-warning-subtle/80',
  // Leaving: wider than the rest and apart from them, so it is never pressed by mistake.
  leave: 'h-12 w-16 bg-destructive text-destructive-foreground hover:bg-destructive/90',
};

export function controlClass(tone: ControlTone): string {
  return `${BASE} ${TONES[tone]}`;
}
