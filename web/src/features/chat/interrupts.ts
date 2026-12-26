import type { NotifyLevel } from '@/shared/api/client';
import { isBotMessage } from '@/features/feeds/botMessage';
import { mentionsPerson, type Mentionable } from './mentions';

/** The parts of an arriving message that decide whether it interrupts. */
export interface Arriving {
  kind?: string;
  content?: string;
  card?: { alert?: boolean } | null;
}

/**
 * Whether a message from somebody else chimes and raises a desktop
 * notification, given what this person chose to hear about from its
 * conversation. The unread count is kept whatever this says.
 *
 * A feed's message follows the server's rule: only an alert (a failure or a
 * rollback) interrupts, as only an alert is notified, and it does so for every
 * level but Nothing, as the server's does. Every other event raises the unread
 * badge only, and text from an outside tool never pings the person it names.
 */
export function interrupts(m: Arriving, level: NotifyLevel | null | undefined, person: Mentionable | null | undefined): boolean {
  const chosen: NotifyLevel = level ?? 'all';
  if (chosen === 'none') return false;
  if (isBotMessage(m)) return m.card?.alert === true;
  if (chosen === 'all') return true;
  return !!person && mentionsPerson(m.content ?? '', person);
}
