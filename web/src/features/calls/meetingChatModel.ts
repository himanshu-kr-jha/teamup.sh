import { byInstantThenId } from '@/shared/utils/instants';
import { plainText } from '@/shared/richText/format';
import type { MeetingChatFile, MeetingChatMessage } from '@/shared/api/client';
import { humanSize } from '@/features/files/size';

/** The LiveKit data topic a meeting's chat travels on (internal/calls). */
export const MEETING_CHAT_TOPIC = 'teamup.meeting-chat';

/** The longest message the server takes, in characters. */
export const MAX_CHAT_MESSAGE = 2000;

/** The most files one message carries (internal/calls maxFilesPerChatMessage). */
export const MAX_FILES_PER_MESSAGE = 10;

function fileFrom(raw: unknown): MeetingChatFile | null {
  if (!raw || typeof raw !== 'object') return null;
  const f = raw as Partial<MeetingChatFile>;
  // Removed by its sender: only its id comes, to keep its place in the message.
  if (typeof f.id === 'string' && f.removed === true) {
    return { id: f.id, filename: '', contentType: '', sizeBytes: 0, removed: true };
  }
  if (typeof f.id !== 'string' || typeof f.filename !== 'string') return null;
  return {
    id: f.id,
    filename: f.filename,
    contentType: typeof f.contentType === 'string' ? f.contentType : '',
    sizeBytes: typeof f.sizeBytes === 'number' ? f.sizeBytes : 0,
    // Only when the server says: a file from before scanning began has none.
    ...(f.scan === 'clean' || f.scan === 'too_large' || f.scan === 'off' ? { scan: f.scan } : {}),
  };
}

/**
 * A chat message from a packet in the room, or null for anything else. Only the
 * server delivers chat: a packet another participant published has a sender,
 * and is ignored, so nobody can put words in somebody else's name.
 */
export function chatFromPacket(
  payload: Uint8Array,
  from: { identity: string } | undefined,
  topic: string | undefined
): MeetingChatMessage | null {
  if (topic !== MEETING_CHAT_TOPIC || from) return null;
  try {
    const m = JSON.parse(new TextDecoder().decode(payload)) as Partial<MeetingChatMessage>;
    if (typeof m.id !== 'string' || typeof m.content !== 'string' || typeof m.senderId !== 'string' || typeof m.createdAt !== 'string') {
      return null;
    }
    const files = Array.isArray(m.files) ? m.files.map(fileFrom).filter((f): f is MeetingChatFile => f !== null) : [];
    return {
      id: m.id,
      callId: String(m.callId ?? ''),
      senderId: m.senderId,
      senderName: String(m.senderName ?? ''),
      guest: !!m.guest,
      ...(m.system ? { system: true } : {}),
      content: m.content,
      ...(files.length ? { files } : {}),
      createdAt: m.createdAt,
    };
  } catch {
    return null;
  }
}

/** Which of a message's files are still there, to tell a message sent again after a removal. */
function filesSignature(m: MeetingChatMessage): string {
  return (m.files ?? []).map((f) => `${f.id}:${f.removed ? 'removed' : ''}`).join(',');
}

/**
 * Messages in the order they were written, each once, whichever way it arrived.
 * A message that comes again with a file its sender removed replaces the one
 * held, so everybody sees "File removed by the sender" in its place.
 */
export function mergeChat(known: MeetingChatMessage[], arrived: MeetingChatMessage[]): MeetingChatMessage[] {
  if (arrived.length === 0) return known;
  const byId = new Map(known.map((m) => [m.id, m]));
  let changed = false;
  for (const m of arrived) {
    const held = byId.get(m.id);
    if (!held || filesSignature(held) !== filesSignature(m)) {
      byId.set(m.id, m);
      changed = true;
    }
  }
  if (!changed) return known;
  // By the moment, not the text: the same moment can be written more than one way.
  return [...byId.values()].sort(byInstantThenId);
}

/**
 * How many messages from other people came after the ones already seen. A line
 * from TeamUp itself is not news from somebody: the call says it another way.
 */
export function unreadCount(messages: MeetingChatMessage[], seen: ReadonlySet<string>, me: string): number {
  return messages.filter((m) => !m.system && m.senderId !== me && !seen.has(m.id)).length;
}

/**
 * Whether a message starts a new group: a different sender, or the same one
 * after a pause, which is when it is worth saying who and when again.
 */
export function startsGroup(prev: MeetingChatMessage | undefined, m: MeetingChatMessage): boolean {
  if (!prev || prev.system || prev.senderId !== m.senderId) return true;
  return new Date(m.createdAt).getTime() - new Date(prev.createdAt).getTime() > 5 * 60_000;
}

const isPicture = (f: MeetingChatFile) => f.contentType.startsWith('image/');

/**
 * A message in one line, where only a line fits, such as over the video while
 * the chat is closed: its words, or what it sent when it is only files.
 */
export function previewText(m: MeetingChatMessage): string {
  if (m.content) return plainText(m.content);
  const all = m.files ?? [];
  if (all.length === 0) return '';
  const files = all.filter((f) => !f.removed);
  if (files.length === 0) return 'File removed by the sender';
  if (files.every(isPicture)) return files.length === 1 ? 'Sent a picture' : `Sent ${files.length} pictures`;
  return files.length === 1 ? `Sent ${files[0].filename}` : `Sent ${files.length} files`;
}

/**
 * Why a file cannot be added to the message, in plain words, or '' when it
 * can. Said before anything is sent, rather than after the bytes have gone up;
 * the server still refuses anything over its limit.
 */
export function fileRefusal(file: { name: string; size: number }, maxBytes: number, alreadyAttached: number): string {
  if (maxBytes <= 0) return 'Sharing files is not set up on this server.';
  if (alreadyAttached >= MAX_FILES_PER_MESSAGE) return `A message can carry up to ${MAX_FILES_PER_MESSAGE} files.`;
  if (file.size <= 0) return `${file.name} is empty.`;
  if (file.size > maxBytes) return `${file.name} is ${humanSize(file.size)}. Files in a meeting can be up to ${humanSize(maxBytes)}.`;
  return '';
}

/** Whether a message can go: words or files, within the limit, with nothing still uploading. */
export function canSend(text: string, files: number, uploading: boolean): boolean {
  const trimmed = text.trim();
  if (uploading || trimmed.length > MAX_CHAT_MESSAGE) return false;
  return trimmed.length > 0 || files > 0;
}
