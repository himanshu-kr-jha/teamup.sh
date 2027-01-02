/**
 * The look of a button in the call's control bar (round one, ticket 09).
 *
 * Every button there is the same 48 px circle, so the bar reads as one row and
 * a finger can hit any of them. The colour follows the state, always together
 * with the button's own label and icon, never in place of them.
 */
export type ControlTone = 'normal' | 'off' | 'active' | 'raised' | 'leave';

// 48 px on a laptop and 52 under a thumb on a phone, as the boards draw them.
const BASE =
  'rounded-full p-0 shadow-none focus-visible:ring-offset-background [&_svg]:size-5 max-sm:[&_svg]:size-[22px] disabled:opacity-50';

// Each hover is said for the dark too: the call is always dark, and the library's
// quiet button turns grey under the pointer there, which would hide the state.
const TONES: Record<ControlTone, string> = {
  // On and quiet: a microphone that is on, a chat that is closed.
  normal: 'size-12 max-sm:size-[52px] bg-secondary text-foreground hover:bg-accent',
  // A camera or microphone that is off: nobody sees or hears you.
  off: 'size-12 max-sm:size-[52px] bg-destructive-subtle text-destructive-subtle-foreground hover:bg-destructive-subtle/80 dark:hover:bg-destructive-subtle/80',
  // Doing something everyone can see: sharing your screen, the chat open.
  active: 'size-12 max-sm:size-[52px] bg-primary text-primary-foreground hover:bg-primary/90 dark:hover:bg-primary/90',
  // Your hand is up.
  raised: 'size-12 max-sm:size-[52px] bg-warning-subtle text-warning-subtle-foreground hover:bg-warning-subtle/80 dark:hover:bg-warning-subtle/80',
  // Leaving: wider than the rest and apart from them, so it is never pressed by mistake.
  leave: 'h-12 w-[72px] max-sm:h-[52px] max-sm:[&_svg]:size-6 bg-destructive text-destructive-foreground hover:bg-destructive/90',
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
    'group relative h-full w-full overflow-hidden rounded-[14px] bg-call-tile',
    speaking && !presenting ? 'ring-[3px] ring-primary' : '',
  ].join(' ');
}

/** The name at the bottom left of a tile, on a chip of its own so it reads over any video. */
export const NAME_CHIP =
  'inline-flex min-w-0 max-w-full items-center gap-1.5 rounded-lg bg-call-chip/70 px-2.5 py-1 text-small font-medium leading-[1.45] text-foreground backdrop-blur-sm';

/**
 * The narrow half of a microphone or camera pill that opens the list of devices.
 * LiveKit's menu button takes these over its own look. Under a finger (a tablet;
 * a phone has it in More) it is a full 44 px wide.
 */
export const DEVICE_MENU_CLASS =
  '!h-12 !w-7 coarse:!w-11 !min-w-0 !rounded-l-none !rounded-r-full !bg-transparent !p-0 !text-current shadow-none hover:!bg-foreground/10 focus-visible:!outline-none focus-visible:!ring-2 focus-visible:!ring-ring after:!hidden [&_svg]:size-4';

/**
 * The call's own dark (globals.css), for the call and for everything it opens:
 * a menu, sheet or dialog is drawn outside the call, in a portal, so it has to
 * say so itself or it comes up in the app's light theme over the dark call.
 */
export const CALL_SURFACE = 'dark call-surface text-foreground';

/** The soft colours a face without a picture is drawn in (the boards' tiles). */
const TINTS = 8; // --call-tint-0 to -7 (globals.css)

/** The same tint for the same name, on every tile and in the people list. */
export function avatarTint(name: string): string {
  let hash = 0;
  for (const ch of name) hash = (hash * 31 + ch.codePointAt(0)!) >>> 0;
  return `hsl(var(--call-tint-${hash % TINTS}))`;
}

/**
 * How long the call has been on, beside its name: "24:18", and "1:02:10" once
 * it passes an hour. Nothing while its start is not known.
 */
export function callElapsed(startedAt: string | undefined | null, now: number): string {
  const start = startedAt ? Date.parse(startedAt) : NaN;
  if (Number.isNaN(start)) return '';
  const total = Math.max(0, Math.floor((now - start) / 1000));
  const h = Math.floor(total / 3600);
  const m = Math.floor((total % 3600) / 60);
  const s = String(total % 60).padStart(2, '0');
  return h > 0 ? `${h}:${String(m).padStart(2, '0')}:${s}` : `${m}:${s}`;
}
