import { describe, expect, it } from 'vitest';
import {
  MUTED_TOPIC,
  REACTIONS,
  REACTION_TOPIC,
  REACTION_SHOWN_MS,
  addFloating,
  liveFloating,
  mutedNotice,
  reactionFromPacket,
} from './roomControls';

const bytes = (v: unknown) => new TextEncoder().encode(JSON.stringify(v));

describe('mute everyone', () => {
  it('tells somebody muted who did it and that they may speak again', () => {
    expect(MUTED_TOPIC).toBe('teamup.muted');
    const text = mutedNotice(bytes({ byId: 'host', by: 'Olga Organizer', everyone: true }), undefined, MUTED_TOPIC, 'me');
    expect(text).toBe('Olga Organizer muted everyone. Turn your mic back on when you want to speak.');
  });

  it('says nothing to whoever pressed it', () => {
    expect(mutedNotice(bytes({ byId: 'me', by: 'Me', everyone: true }), undefined, MUTED_TOPIC, 'me')).toBeNull();
  });

  it('believes only the server', () => {
    expect(mutedNotice(bytes({ byId: 'x', by: 'X', everyone: true }), { identity: 'x' }, MUTED_TOPIC, 'me')).toBeNull();
    expect(mutedNotice(bytes({ byId: 'x', by: 'X', everyone: true }), undefined, 'teamup.other', 'me')).toBeNull();
    expect(mutedNotice(new TextEncoder().encode('not json'), undefined, MUTED_TOPIC, 'me')).toBeNull();
  });

  it('names nobody when the server could not', () => {
    expect(mutedNotice(bytes({ byId: 'host', by: '', everyone: true }), undefined, MUTED_TOPIC, 'me')).toBe(
      'The host muted everyone. Turn your mic back on when you want to speak.'
    );
  });
});

describe('reactions', () => {
  it('offers the same six as the server', () => {
    expect(REACTIONS).toEqual(['👍', '👏', '❤️', '😂', '😮', '🎉']);
    expect(REACTION_TOPIC).toBe('teamup.reaction');
  });

  it('reads a reaction the server sent', () => {
    expect(reactionFromPacket(bytes({ userId: 'u1', name: 'Asha', emoji: '🎉', at: 'x' }), undefined, REACTION_TOPIC)).toEqual({
      userId: 'u1',
      name: 'Asha',
      emoji: '🎉',
    });
  });

  it('ignores anything else', () => {
    expect(reactionFromPacket(bytes({ userId: 'u1', emoji: '🎉' }), { identity: 'u1' }, REACTION_TOPIC)).toBeNull();
    expect(reactionFromPacket(bytes({ userId: 'u1', emoji: '💩' }), undefined, REACTION_TOPIC)).toBeNull();
    expect(reactionFromPacket(bytes({ emoji: '🎉' }), undefined, REACTION_TOPIC)).toBeNull();
    expect(reactionFromPacket(bytes({ userId: 'u1', emoji: '🎉' }), undefined, 'teamup.muted')).toBeNull();
  });

  it('floats each reaction for a few seconds, a handful at most per person', () => {
    let list = addFloating([], { userId: 'u1', name: 'A', emoji: '👏' }, 1000);
    list = addFloating(list, { userId: 'u1', name: 'A', emoji: '🎉' }, 1100);
    expect(liveFloating(list, 1200).map((f) => f.emoji)).toEqual(['👏', '🎉']);
    expect(liveFloating(list, 1000 + REACTION_SHOWN_MS + 1)).toHaveLength(1);
    expect(liveFloating(list, 1100 + REACTION_SHOWN_MS + 1)).toHaveLength(0);
    for (let i = 0; i < 20; i++) list = addFloating(list, { userId: 'u2', name: 'B', emoji: '👍' }, 2000 + i);
    expect(list.filter((f) => f.userId === 'u2').length).toBeLessThanOrEqual(5);
    // Each has a key of its own, for React.
    expect(new Set(list.map((f) => f.key)).size).toBe(list.length);
  });
});
