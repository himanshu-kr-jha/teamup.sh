/**
 * How a sender is drawn in Mail (.scratch/mail/spec.md, "Sender pictures and
 * BIMI"). The server says who a sender is: a colleague carries their TeamUp
 * picture, the organization's own addresses (noreply@, a shared inbox, a team
 * address) say so, and everybody else carries neither. Pure, so it can be
 * tested on its own.
 */
import type { Person } from './list';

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
