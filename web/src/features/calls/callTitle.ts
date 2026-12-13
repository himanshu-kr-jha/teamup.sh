/**
 * What a call is called, for whoever is looking.
 *
 * The server works the name out (internal/callname): a typed title always wins,
 * otherwise a call from a channel is "#design call", and any other call is named
 * after the people in it apart from you, "Call with Bob", or after whoever
 * started it while nobody else is there, "Olivia's call". It sends that as
 * `displayTitle`, so this only picks it, falling back to the typed title and
 * then to a plain word for a response that has neither.
 */
export function callName(
  call: { displayTitle?: string | null; title?: string | null } | null | undefined,
  fallback = 'Call'
): string {
  return call?.displayTitle?.trim() || call?.title?.trim() || fallback;
}

/** The longest name a call can be given, as the server allows. */
export const MAX_CALL_TITLE = 120;

/**
 * A name as it is typed into the rename box, as the server will keep it:
 * trimmed, with line breaks and runs of spaces made one space.
 */
export function cleanCallTitle(raw: string): string {
  return raw.replace(/\s+/g, ' ').trim();
}

/** Why a new name would be refused, or undefined when it is fine. */
export function callTitleProblem(clean: string): string | undefined {
  if (!clean) return 'Give the call a name';
  if ([...clean].length > MAX_CALL_TITLE) return `At most ${MAX_CALL_TITLE} characters`;
  return undefined;
}

/** What the browser tab says while you are in a call. */
export function callTabTitle(name: string, app = 'TeamUp'): string {
  return name ? `${name} - ${app}` : app;
}

/** "Alice" for "Alice Archer": what fits on a small tile. */
export function firstNameOf(name: string): string {
  return name.trim().split(/\s+/)[0] || name;
}

/** The LiveKit data topic a call's new name reaches guests on. */
export const CALL_TITLE_TOPIC = 'teamup.call-title';

/**
 * The new name a packet carries, or null when it is not a rename the guest
 * room should believe: only the server's packets, on their own topic, count.
 * The server sends with no sender, so a packet from any participant is ignored.
 */
export function callTitlePacket(
  payload: Uint8Array,
  from: { identity: string } | undefined,
  topic: string | undefined
): string | null {
  if (topic !== CALL_TITLE_TOPIC || from) return null;
  try {
    const title = (JSON.parse(new TextDecoder().decode(payload)) as { title?: unknown }).title;
    return typeof title === 'string' && title.trim() ? title : null;
  } catch {
    return null;
  }
}
