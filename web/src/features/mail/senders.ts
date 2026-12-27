/**
 * How a sender is drawn in Mail (.scratch/mail/spec.md, "Sender pictures and
 * BIMI"). The server says who a sender is: a colleague carries their TeamUp
 * picture, the organization's own addresses (noreply@, a shared inbox, a team
 * address) say so, and everybody else carries neither. Pure, so it can be
 * tested on its own.
 */
import { personLabel, type Person } from './list';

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
