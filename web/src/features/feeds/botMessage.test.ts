import { describe, expect, it } from 'vitest';
import { authorKey, botActions, isBotMessage } from './botMessage';

const person = { userId: 'u1', kind: 'user' as const };
const bot = { userId: '00000000-0000-0000-0000-000000000000', kind: 'bot' as const, bot: { name: 'Tekton', feedId: 'f1' } };

describe('isBotMessage', () => {
  it('is a message of kind bot', () => {
    expect(isBotMessage(bot)).toBe(true);
    expect(isBotMessage(person)).toBe(false);
    expect(isBotMessage({})).toBe(false);
  });
});

describe('authorKey', () => {
  it('groups a person by who they are and a bot by its feed', () => {
    expect(authorKey(person)).toBe('u1');
    expect(authorKey(bot)).toBe('bot:f1');
  });

  it('two bots of different feeds do not group, though both have the nil user', () => {
    expect(authorKey(bot)).not.toBe(authorKey({ ...bot, bot: { name: 'Harbor', feedId: 'f2' } }));
  });

  it('a bot whose feed was deleted groups by its name', () => {
    expect(authorKey({ ...bot, bot: { name: 'Tekton', feedId: null } })).toBe('bot:name:Tekton');
  });
});

describe('botActions', () => {
  it('a bot message cannot be edited, and is deleted only by whoever administers the conversation', () => {
    expect(botActions(false)).toEqual({ canEdit: false, canDelete: false });
    expect(botActions(true)).toEqual({ canEdit: false, canDelete: true });
  });
});
