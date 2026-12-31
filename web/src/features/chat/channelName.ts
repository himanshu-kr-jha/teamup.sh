/**
 * A channel's name is a slug, as in Slack: lowercase letters a-z, digits and
 * single hyphens between them, at most 80 characters, like team-design.
 *
 * The server refuses anything else (internal/chat/channelname.go holds the
 * same rules and the same words), and migration 0085 converted the names made
 * before the rule by channelNameSlug. The box converts as the person types, so
 * they never meet the refusal.
 */

/** The longest a channel's name may be; the server holds the same number. */
export const MAX_CHANNEL_NAME = 80;

/** What the server answers for a name that is not a slug. */
export const CHANNEL_NAME_FORMAT_MESSAGE = 'Use lowercase letters, numbers and hyphens, like team-design.';

const VALID = /^[a-z0-9]+(-[a-z0-9]+)*$/;

/** Whether the server takes this name as it is. */
export function isValidChannelName(name: string): boolean {
  return name.length <= MAX_CHANNEL_NAME && VALID.test(name);
}

/** Capitals A-Z only: anything else that is not a-z or 0-9 becomes a hyphen anyway. */
const lowerAscii = (s: string) => s.replace(/[A-Z]/g, (c) => c.toLowerCase());

/**
 * What the box holds once a person has typed `raw`: capitals lowercase, every
 * run of anything else one hyphen, no hyphen at the start. A hyphen at the end
 * stays, so the next word can follow it; it goes on submit (finishChannelName).
 * It is not cut at 80 characters, so the box can say the name is too long
 * rather than silently losing what was pasted.
 */
export function typeChannelName(raw: string): string {
  return lowerAscii(raw).replace(/[^a-z0-9]+/g, '-').replace(/^-+/, '');
}

/** The name to send for what the box holds: without the hyphen at the end. */
export function finishChannelName(typed: string): string {
  return typed.replace(/-+$/, '');
}

/**
 * The nearest channel name to any text, as the server and migration 0085 have
 * it: "" when nothing in it is a letter a-z or a digit.
 */
export function channelNameSlug(text: string): string {
  const slug = finishChannelName(typeChannelName(text));
  return slug.length > MAX_CHANNEL_NAME ? finishChannelName(slug.slice(0, MAX_CHANNEL_NAME)) : slug;
}

/** What is wrong with what the box holds, in the server's words, or "". */
export function channelNameProblem(typed: string): string {
  const name = finishChannelName(typed);
  if (name.length > MAX_CHANNEL_NAME) return `At most ${MAX_CHANNEL_NAME} characters.`;
  if (name && !isValidChannelName(name)) return CHANNEL_NAME_FORMAT_MESSAGE;
  return '';
}

/** Where the caret belongs after `raw` is converted, given where it was in `raw`. */
export function caretAfterTyping(raw: string, caret: number): number {
  return Math.min(typeChannelName(raw.slice(0, caret)).length, typeChannelName(raw).length);
}

/**
 * Whether a conversation of this type has a name somebody may change: a
 * direct message, a feed conversation and a person's own chat are shown with
 * somebody else's name, and the server refuses to rename them.
 */
export function hasOwnName(type: string | undefined): boolean {
  return type !== 'dm' && type !== 'feed' && type !== 'self';
}
