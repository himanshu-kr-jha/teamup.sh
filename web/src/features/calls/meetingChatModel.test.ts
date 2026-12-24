import { describe, expect, it } from 'vitest';
import {
  MAX_CHAT_MESSAGE,
  MAX_FILES_PER_MESSAGE,
  MEETING_CHAT_TOPIC,
  canSend,
  chatFromPacket,
  fileRefusal,
  mergeChat,
  previewText,
  startsGroup,
  unreadCount,
} from './meetingChatModel';
import type { MeetingChatMessage } from '@/shared/api/client';

const msg = (id: string, senderId: string, createdAt: string, content = 'hi'): MeetingChatMessage => ({
  id,
  callId: 'c',
  senderId,
  senderName: senderId,
  guest: false,
  content,
  createdAt,
});

const packet = (m: unknown) => new TextEncoder().encode(JSON.stringify(m));

describe('meeting chat', () => {
  it('takes chat only from the server, on its own topic', () => {
    const m = msg('1', 'ann', '2026-11-12T10:00:00Z');
    expect(chatFromPacket(packet(m), undefined, MEETING_CHAT_TOPIC)).toEqual(m);
    expect(chatFromPacket(packet(m), { identity: 'mallory' }, MEETING_CHAT_TOPIC)).toBeNull();
    expect(chatFromPacket(packet(m), undefined, 'something-else')).toBeNull();
    expect(chatFromPacket(new TextEncoder().encode('not json'), undefined, MEETING_CHAT_TOPIC)).toBeNull();
    expect(chatFromPacket(packet({ id: '1' }), undefined, MEETING_CHAT_TOPIC)).toBeNull();
  });

  it('keeps each message once, in the order it was written', () => {
    const a = msg('a', 'ann', '2026-11-12T10:00:00Z');
    const b = msg('b', 'ben', '2026-11-12T10:01:00Z');
    const c = msg('c', 'ann', '2026-11-12T10:02:00Z');
    const known = [a, c];
    expect(mergeChat(known, [b, a])).toEqual([a, b, c]);
    expect(mergeChat(known, [a])).toBe(known);
  });

  it('orders by the moment, however the time is written', () => {
    const early = msg('z', 'ann', '2026-11-12T12:09:00.123456+05:30');
    const late = msg('a', 'pat', '2026-11-12T06:40:00.123456789Z');
    expect(mergeChat([late], [early]).map((m) => m.id)).toEqual(['z', 'a']);
  });

  it('counts what other people wrote that has not been seen', () => {
    const list = [msg('a', 'ann', '1'), msg('b', 'me', '2'), msg('c', 'ben', '3')];
    expect(unreadCount(list, new Set(['a']), 'me')).toBe(1);
    expect(unreadCount(list, new Set(), 'me')).toBe(2);
  });

  it('names the sender again for somebody else, or after a pause', () => {
    const a = msg('a', 'ann', '2026-11-12T10:00:00Z');
    expect(startsGroup(undefined, a)).toBe(true);
    expect(startsGroup(a, msg('b', 'ann', '2026-11-12T10:01:00Z'))).toBe(false);
    expect(startsGroup(a, msg('b', 'ben', '2026-11-12T10:01:00Z'))).toBe(true);
    expect(startsGroup(a, msg('b', 'ann', '2026-11-12T10:06:00Z'))).toBe(true);
  });
});

describe('files in a meeting chat', () => {
  const file = (id: string, filename: string, contentType: string, sizeBytes = 10) => ({ id, filename, contentType, sizeBytes });

  it('takes the files a message carries from its packet, and nothing that is not one', () => {
    const m = { ...msg('1', 'ann', '2026-11-12T10:00:00Z', ''), files: [file('f1', 'chart.png', 'image/png', 99)] };
    expect(chatFromPacket(packet(m), undefined, MEETING_CHAT_TOPIC)).toEqual(m);
    const odd = { ...m, files: [file('f1', 'chart.png', 'image/png'), { id: 7 }, 'nope', null] };
    expect(chatFromPacket(packet(odd), undefined, MEETING_CHAT_TOPIC)?.files).toEqual([file('f1', 'chart.png', 'image/png')]);
    const none = { ...msg('2', 'ann', '2026-11-12T10:00:00Z'), files: 'nope' };
    expect(chatFromPacket(packet(none), undefined, MEETING_CHAT_TOPIC)).not.toHaveProperty('files');
  });

  it('says what a message of only files is, where only a line fits', () => {
    const base = msg('1', 'ann', '2026-11-12T10:00:00Z', '');
    expect(previewText({ ...base, content: 'Hello' , files: [file('f', 'a.png', 'image/png')] })).toBe('Hello');
    expect(previewText({ ...base, files: [file('f', 'a.png', 'image/png')] })).toBe('Sent a picture');
    expect(previewText({ ...base, files: [file('f', 'a.png', 'image/png'), file('g', 'b.jpg', 'image/jpeg')] })).toBe('Sent 2 pictures');
    expect(previewText({ ...base, files: [file('f', 'Plan.pdf', 'application/pdf')] })).toBe('Sent Plan.pdf');
    expect(previewText({ ...base, files: [file('f', 'a.png', 'image/png'), file('g', 'Plan.pdf', 'application/pdf')] })).toBe('Sent 2 files');
    expect(previewText(base)).toBe('');
  });

  it('refuses a file too large to share, in plain words, before it is sent', () => {
    const max = 16 * 1024 * 1024;
    expect(fileRefusal({ name: 'film.mp4', size: 40 * 1024 * 1024 }, max, 0)).toBe('film.mp4 is 40 MB. Files in a meeting can be up to 16 MB.');
    expect(fileRefusal({ name: 'empty.txt', size: 0 }, max, 0)).toBe('empty.txt is empty.');
    expect(fileRefusal({ name: 'a.png', size: 10 }, max, MAX_FILES_PER_MESSAGE)).toBe(`A message can carry up to ${MAX_FILES_PER_MESSAGE} files.`);
    expect(fileRefusal({ name: 'a.png', size: max }, max, 0)).toBe('');
    expect(fileRefusal({ name: 'a.png', size: 10 }, 0, 0)).toBe('Sharing files is not set up on this server.');
  });

  it('sends words, files or both, but not nothing, and not while a file is still going up', () => {
    expect(canSend('hi', 0, false)).toBe(true);
    expect(canSend('', 1, false)).toBe(true);
    expect(canSend('   ', 0, false)).toBe(false);
    expect(canSend('hi', 1, true)).toBe(false);
    expect(canSend('x'.repeat(MAX_CHAT_MESSAGE + 1), 1, false)).toBe(false);
  });
});
