/**
 * How a sender is drawn in Mail (.scratch/mail/spec.md, "Sender pictures and
 * BIMI"). The server says who a sender is: a colleague carries their TeamUp
 * picture, the organization's own addresses (noreply@, a shared inbox, a team
 * address) say so, and everybody else carries neither. Pure, so it can be
 * tested on its own.
 */
import { fromPerson, personLabel, type Person } from './list';

export type SenderLook = { kind: 'picture'; src: string } | { kind: 'logo'; src: string | null } | { kind: 'initials' };

/** A person's picture on this server, as Settings stores it, and nothing else: never a picture from outside. */
const OWN_PICTURE = /^\/api\/users\/[^/?#\\]+\/avatar(\?[^#]*)?$/;

/** How to draw a sender, given the organization's logo (empty when it has none: TeamUp's own mark). */
export function senderLook(person: Person | undefined, logoUrl: string | null | undefined): SenderLook {
  if (!person) return { kind: 'initials' };
  if (person.organization) return { kind: 'logo', src: logoUrl || null };
  const picture = person.picture?.trim() ?? '';
  if (OWN_PICTURE.test(picture)) return { kind: 'picture', src: picture };
  return { kind: 'initials' };
}

/**
 * The soft colours initials sit on (MailMain and PhoneMail boards), each with
 * its dark-mode twin. The text on them is the page's own, so it reads on both.
 */
export const SENDER_TINTS = [
  'bg-[#fde6d4] dark:bg-[#4a3222]',
  'bg-[#ffe7a3] dark:bg-[#4a3d12]',
  'bg-[#e4ecfb] dark:bg-[#24314a]',
  'bg-[#f3e3f7] dark:bg-[#3d2742]',
  'bg-[#c9caff] dark:bg-[#2f3066]',
  'bg-[#bde7ef] dark:bg-[#1d3f46]',
  'bg-[#cdeae2] dark:bg-[#1e3d35]',
] as const;

/** A sender's colour, always the same for one address, and their shape: a person round, a machine (billing@, no-reply@) square. */
export function senderTint(person: Person | undefined): { tint: (typeof SENDER_TINTS)[number]; shape: 'round' | 'square' } {
  const key = (person?.address || personLabel(person) || '').toLowerCase();
  let h = 0;
  for (let i = 0; i < key.length; i++) h = (h * 31 + key.charCodeAt(i)) >>> 0;
  return {
    tint: SENDER_TINTS[h % SENDER_TINTS.length],
    shape: person && !person.organization && !fromPerson({ from: [person] }) ? 'square' : 'round',
  };
}

/** Whom a row's picture is of: the first person of the conversation, as the row names them first. */
export function rowSender(from: Person[] | undefined): Person | undefined {
  return from?.[0];
}

/** How much of the disc's diameter a logo may cover and still keep clear of its edge. */
const LOGO_MARGIN = 0.92;

/**
 * The box a logo of this shape (width over height) is drawn in inside a round
 * avatar, as percentages of the disc's diameter: the largest rectangle of that
 * shape whose corners stay inside the circle, a little smaller for a margin.
 * A wide logo gets nearly the whole width, so a 3:1 wordmark stays readable,
 * where a fixed square box shrank it to a speck.
 */
export function logoBox(aspect: number): { width: number; height: number } {
  const a = Number.isFinite(aspect) && aspect > 0 ? aspect : 1;
  const diagonal = Math.hypot(a, 1);
  return { width: (100 * LOGO_MARGIN * a) / diagonal, height: (100 * LOGO_MARGIN) / diagonal };
}

/** What a message says when it claims an address TeamUp knows but the mail server could not confirm it. */
export function unconfirmedNote(person: Person | undefined): string {
  if (!person?.unconfirmed) return '';
  return `Could not confirm this came from ${personLabel(person)}.`;
}
