/**
 * The words of a guest's waiting screen: how long until the meeting, or how
 * late it is running, and the time in the guest's own zone.
 */

export type Countdown = {
  text: string;
  /** later: hours or days away; soon: within the hour; now: about to start; late: past its start. */
  tone: 'later' | 'soon' | 'now' | 'late';
};

const MINUTE = 60_000;

function plural(n: number, one: string): string {
  return `${n} ${one}${n === 1 ? '' : 's'}`;
}

/** "45 minutes", "1 hour", "2 hours 5 minutes". */
export function span(minutes: number): string {
  const h = Math.floor(minutes / 60);
  const m = minutes % 60;
  if (h === 0) return plural(m, 'minute');
  if (m === 0) return plural(h, 'hour');
  return `${plural(h, 'hour')} ${plural(m, 'minute')}`;
}

/**
 * Where a meeting that has not started stands: "Starts in 12 minutes",
 * "Starting now" within a minute either side of its start, and "Running 5
 * minutes late" once past it with nobody from the organization there yet.
 */
export function countdown(startsAt: string | undefined, now: Date): Countdown | null {
  if (!startsAt) return null;
  const diff = new Date(startsAt).getTime() - now.getTime();
  if (Math.abs(diff) < MINUTE) return { text: 'Starting now', tone: 'now' };
  if (diff < 0) return { text: `Running ${span(Math.floor(-diff / MINUTE))} late`, tone: 'late' };
  const minutes = Math.ceil(diff / MINUTE);
  if (minutes < 60) return { text: `Starts in ${plural(minutes, 'minute')}`, tone: 'soon' };
  if (minutes < 24 * 60) {
    // Past three hours, to the quarter hour: it need not tick by the minute that far ahead.
    const rounded = minutes < 3 * 60 ? minutes : Math.round(minutes / 15) * 15;
    return { text: `Starts in ${span(rounded)}`, tone: 'later' };
  }
  return { text: `Starts in ${plural(Math.round(minutes / (24 * 60)), 'day')}`, tone: 'later' };
}

function zonePart(at: Date, timeZone: string | undefined, style: 'long' | 'shortOffset'): string {
  try {
    const parts = new Intl.DateTimeFormat('en-US', { timeZone, timeZoneName: style }).formatToParts(at);
    return parts.find((p) => p.type === 'timeZoneName')?.value ?? '';
  } catch {
    return '';
  }
}

/**
 * The guest's own time zone by name and offset, as "India Standard Time
 * (GMT+5:30)", or its IANA name where the browser has no name for it.
 */
export function zoneName(at: Date, timeZone?: string): string {
  const name = zonePart(at, timeZone, 'long') || timeZone || Intl.DateTimeFormat().resolvedOptions().timeZone || '';
  const offset = zonePart(at, timeZone, 'shortOffset');
  return offset && offset !== name && !name.includes('Coordinated Universal') ? `${name} (${offset})` : name;
}

/**
 * "Alice Adams, Bob Brown and 2 guests", of the people invited, for a line of
 * text beside their pictures.
 */
export function invitedLine(names: string[], more: number, guests: number): string {
  const items = [...names];
  if (more > 0) items.push(`${more} more`);
  if (guests > 0) items.push(guests === 1 ? '1 guest' : `${guests} guests`);
  if (items.length === 0) return '';
  if (items.length === 1) return items[0];
  return `${items.slice(0, -1).join(', ')} and ${items[items.length - 1]}`;
}

/** What a guest agrees to by joining, matching what TeamUp does in the meeting. */
export function consentLine(notes: boolean, recording: boolean): string {
  if (notes && recording) return 'By joining you agree that this meeting is recorded and transcribed.';
  if (notes) return "By joining you agree that this meeting is transcribed. TeamUp's note-taker writes the minutes from what is said.";
  if (recording) return 'By joining you agree that this meeting is recorded.';
  return '';
}
