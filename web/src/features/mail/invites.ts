/**
 * The words and rules of an invitation that arrives by mail (.scratch/mail/spec.md,
 * section 7): how its time reads in the viewer's zone and the organizer's, the
 * state words on the message, the calendar and a meeting's guest list, and
 * which states count as busy. Pure, so each can be tested on its own.
 */
import type { Person } from './list';

/** Where an invitation stands for the person it was sent to. */
export type InviteState = 'invited' | 'accepted' | 'tentative' | 'declined' | 'cancelled';

/** What a person can answer; the same words the server stores. */
export type InviteAnswer = 'accepted' | 'tentative' | 'declined';

export const INVITE_ANSWERS: InviteAnswer[] = ['accepted', 'tentative', 'declined'];

/** An invitation in a message, as the server describes it. */
export interface MailInvite {
  /** The invitation on the reader's calendar; absent when it is on nobody's (a shared inbox, a guest's answer, one not checked, one in Spam). */
  id?: string;
  /** REQUEST, CANCEL or REPLY. */
  method?: string;
  title: string;
  /** An instant (RFC 3339), or a plain date (YYYY-MM-DD) for an all-day event. */
  start: string;
  end: string;
  allDay: boolean;
  /** The organizer's zone, an IANA name; empty when the invitation named none. */
  timeZone?: string;
  location?: string;
  link?: string;
  organizer: Person | string;
  state: InviteState;
  /** This message is older than the invitation as it now is. */
  stale?: boolean;
  /** This message changed an earlier version of the invitation. */
  updated?: boolean;
  /** The change of time cleared the answer given to the old one. */
  answerCleared?: boolean;
  /** The sender could not be checked to be the organizer; warning says so. */
  unverified?: boolean;
  warning?: string;
  /** It repeats by a rule TeamUp does not repeat, so only its first time is on the calendar. */
  repeatsUnsupported?: boolean;
  /** On a guest's answer: who answered. */
  repliedBy?: Person;
  /** Whether the person may answer: not for a cancelled one, nor one in a shared inbox. */
  canAnswer: boolean;
}

const STATE_WORD: Record<InviteState, string> = {
  invited: 'Invited',
  accepted: 'Accepted',
  tentative: 'Maybe',
  declined: 'Declined',
  cancelled: 'Cancelled',
};

export function inviteStateWord(state: InviteState): string {
  return STATE_WORD[state];
}

/** The state the server named, in whichever of its words; undefined for none or something unknown. */
export function normalizeInviteState(raw: string | null | undefined): InviteState | undefined {
  switch (raw?.trim().toLowerCase()) {
    case 'invited':
    case 'needs-action':
    case 'needs_action':
    case 'needsaction':
      return 'invited';
    case 'accepted':
    case 'accept':
      return 'accepted';
    case 'tentative':
    case 'maybe':
      return 'tentative';
    case 'declined':
    case 'decline':
      return 'declined';
    case 'cancelled':
    case 'canceled':
      return 'cancelled';
    default:
      return undefined;
  }
}

/** Only an accepted event takes the person's time, and any event that does not come from mail. */
export function countsAsBusy(state: InviteState | undefined): boolean {
  return state === undefined || state === 'accepted';
}

const ANSWER_WORD: Record<InviteAnswer, string> = { accepted: 'Accept', tentative: 'Maybe', declined: 'Decline' };

/** The button for an answer. */
export function answerWord(answer: InviteAnswer): string {
  return ANSWER_WORD[answer];
}

/** What a guest from outside answered to a meeting invitation, in the guest list's words. */
export function guestResponseWord(response: string | null | undefined): string {
  switch (normalizeInviteState(response ?? undefined)) {
    case 'accepted':
      return 'Accepted';
    case 'declined':
      return 'Declined';
    case 'tentative':
      return 'Maybe';
    default:
      return 'No answer yet';
  }
}

/** "Ravi Kumar (ravi@partner.test)", or the address alone. */
export function organizerLabel(o: Person | string | undefined): string {
  if (!o) return '';
  if (typeof o === 'string') return o;
  const name = o.name?.trim();
  return name && name !== o.address ? `${name} (${o.address})` : o.address;
}

/** The zone this browser keeps. */
export function viewerZone(): string {
  try {
    return Intl.DateTimeFormat().resolvedOptions().timeZone || 'UTC';
  } catch {
    return 'UTC';
  }
}

function validZone(zone: string | undefined): zone is string {
  if (!zone) return false;
  try {
    new Intl.DateTimeFormat('en-GB', { timeZone: zone });
    return true;
  } catch {
    return false;
  }
}

interface Parts {
  weekday: string;
  day: string;
  month: string;
  year: string;
  hour: string;
  minute: string;
}

function partsIn(date: Date, zone: string): Parts {
  const out: Record<string, string> = {};
  for (const p of new Intl.DateTimeFormat('en-GB', {
    timeZone: zone,
    weekday: 'short',
    day: 'numeric',
    month: 'short',
    year: 'numeric',
    hour: '2-digit',
    minute: '2-digit',
    hourCycle: 'h23',
  }).formatToParts(date)) {
    out[p.type] = p.value;
  }
  return out as unknown as Parts;
}

const dayText = (p: Parts) => `${p.weekday} ${p.day} ${p.month} ${p.year}`;
const clock = (p: Parts) => `${p.hour}:${p.minute}`;

/** A plain date as the day it names, whatever the zone. */
function plainDay(value: string): Date {
  return new Date(`${value.slice(0, 10)}T12:00:00Z`);
}

/** The first day as a calendar tile shows it, in the viewer's zone: "Jan", "5", "Tue". */
export function inviteDayTile(invite: Pick<MailInvite, 'start' | 'allDay'>, zone: string): { month: string; day: string; weekday: string } {
  const p = invite.allDay ? partsIn(plainDay(invite.start), 'UTC') : partsIn(new Date(invite.start), validZone(zone) ? zone : 'UTC');
  return { month: p.month, day: p.day, weekday: p.weekday };
}

/** When it is, in the viewer's zone: "Tue 5 Jan 2027, 15:00 to 16:00". */
export function inviteTime(invite: Pick<MailInvite, 'start' | 'end' | 'allDay'>, zone: string): string {
  if (invite.allDay) {
    const first = plainDay(invite.start);
    let last = plainDay(invite.end);
    // An all-day event's end is the day after its last.
    if (last.getTime() > first.getTime()) last = new Date(last.getTime() - 86_400_000);
    const a = dayText(partsIn(first, 'UTC'));
    const b = dayText(partsIn(last, 'UTC'));
    return a === b ? `${a}, all day` : `${a} to ${b}, all day`;
  }
  const z = validZone(zone) ? zone : 'UTC';
  const s = partsIn(new Date(invite.start), z);
  const e = partsIn(new Date(invite.end), z);
  if (dayText(s) === dayText(e)) return `${dayText(s)}, ${clock(s)} to ${clock(e)}`;
  return `${dayText(s)}, ${clock(s)} to ${dayText(e)}, ${clock(e)}`;
}

/**
 * The time on the organizer's clock, "04:30 to 05:30 in America/New_York", only
 * when it reads differently from the viewer's: nothing for the same zone, an
 * all-day event or a zone that cannot be read.
 */
export function inviteOrganizerTime(invite: Pick<MailInvite, 'start' | 'end' | 'allDay' | 'timeZone'>, zone: string): string | null {
  if (invite.allDay || !validZone(invite.timeZone) || invite.timeZone === zone) return null;
  const mine = validZone(zone) ? zone : 'UTC';
  const start = new Date(invite.start);
  const end = new Date(invite.end);
  const theirs = invite.timeZone;
  const a = partsIn(start, theirs);
  const b = partsIn(end, theirs);
  const m = partsIn(start, mine);
  const n = partsIn(end, mine);
  if (clock(a) === clock(m) && clock(b) === clock(n) && dayText(a) === dayText(m)) return null;
  const range = dayText(a) === dayText(b) ? `${clock(a)} to ${clock(b)}` : `${dayText(a)}, ${clock(a)} to ${dayText(b)}, ${clock(b)}`;
  const day = dayText(a) === dayText(m) ? '' : `${dayText(a)}, `;
  return `${day}${range} in ${theirs}`;
}
