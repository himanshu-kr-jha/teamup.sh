/**
 * The look of a button in the call's control bar (round one, ticket 09).
 *
 * Every button there is the same 48 px circle, so the bar reads as one row and
 * a finger can hit any of them. The colour follows the state, always together
 * with the button's own label and icon, never in place of them.
 */
export type ControlTone = 'normal' | 'off' | 'active' | 'raised' | 'leave';

const BASE =
  'rounded-full p-0 shadow-none focus-visible:ring-offset-background [&_svg]:size-5 disabled:opacity-50';

// Each hover is said for the dark too: the call is always dark, and the library's
// quiet button turns grey under the pointer there, which would hide the state.
const TONES: Record<ControlTone, string> = {
  // On and quiet: a microphone that is on, a chat that is closed.
  normal: 'size-12 bg-secondary text-foreground hover:bg-accent',
  // A camera or microphone that is off: nobody sees or hears you.
  off: 'size-12 bg-destructive-subtle text-destructive-subtle-foreground hover:bg-destructive-subtle/80 dark:hover:bg-destructive-subtle/80',
  // Doing something everyone can see: sharing your screen, the chat open.
  active: 'size-12 bg-primary text-primary-foreground hover:bg-primary/90 dark:hover:bg-primary/90',
  // Your hand is up.
  raised: 'size-12 bg-warning-subtle text-warning-subtle-foreground hover:bg-warning-subtle/80 dark:hover:bg-warning-subtle/80',
  // Leaving: wider than the rest and apart from them, so it is never pressed by mistake.
  leave: 'h-12 w-16 bg-destructive text-destructive-foreground hover:bg-destructive/90',
};

export function controlClass(tone: ControlTone): string {
  return `${BASE} ${TONES[tone]}`;
}

/**
 * The card a person or a shared screen sits on. Whoever is talking is outlined
 * in Pine, so a room of faces still tells you where to look; a shared screen is
 * not a person talking, so it never is.
 */
export function tileFrameClass({ speaking, presenting }: { speaking: boolean; presenting: boolean }): string {
  return [
    'group relative h-full w-full overflow-hidden rounded-xl bg-secondary',
    speaking && !presenting ? 'ring-2 ring-primary' : 'ring-1 ring-border/60',
  ].join(' ');
}

/** The name at the bottom left of a tile, on a chip of its own so it reads over any video. */
export const NAME_CHIP =
  'inline-flex min-w-0 max-w-full items-center gap-1.5 rounded-md bg-background/80 px-2 py-1 text-caption font-medium text-foreground backdrop-blur-sm';

/**
 * The narrow half of a microphone or camera pill that opens the list of devices.
 * LiveKit's menu button takes these over its own look. Under a finger (a tablet;
 * a phone has it in More) it is a full 44 px wide.
 */
export const DEVICE_MENU_CLASS =
  '!h-12 !w-8 coarse:!w-11 !min-w-0 !rounded-l-none !rounded-r-full !bg-transparent !p-0 !text-current shadow-none hover:!bg-foreground/10 focus-visible:!outline-none focus-visible:!ring-2 focus-visible:!ring-ring after:!hidden [&_svg]:size-4';
