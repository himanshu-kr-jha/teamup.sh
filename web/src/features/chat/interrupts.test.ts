import { describe, expect, it } from 'vitest';
import { interrupts } from './interrupts';

const me = { id: 'u1', name: 'Alice Archer', email: 'alice@e2e.test' };
const nil = '00000000-0000-0000-0000-000000000000';

describe('interrupts', () => {
  it('a person writing chimes for All messages and for a mention under Only @mentions', () => {
    const said = { userId: 'u2', content: 'hello' };
    expect(interrupts(said, 'all', me)).toBe(true);
    expect(interrupts(said, null, me)).toBe(true);
    expect(interrupts(said, 'mentions', me)).toBe(false);
    expect(interrupts({ ...said, content: 'hi @alice' }, 'mentions', me)).toBe(true);
    expect(interrupts(said, 'none', me)).toBe(false);
  });

  it('a feed event that is not an alert only raises the unread badge, whatever the level', () => {
    const event = { userId: nil, kind: 'bot', content: 'billing-api: Deployed 1.4.2', card: { alert: false } };
    expect(interrupts(event, 'all', me)).toBe(false);
    expect(interrupts(event, null, me)).toBe(false);
    expect(interrupts(event, 'mentions', me)).toBe(false);
  });

  it('text from a tool never pings the person it names', () => {
    const event = { userId: nil, kind: 'bot', content: 'build log: thanks @alice', card: { alert: false } };
    expect(interrupts(event, 'mentions', me)).toBe(false);
  });

  it('an alert interrupts, as the server notifies it, unless the conversation is set to Nothing', () => {
    const alert = { userId: nil, kind: 'bot', content: 'billing-api: build failed', card: { alert: true } };
    expect(interrupts(alert, 'all', me)).toBe(true);
    expect(interrupts(alert, 'mentions', me)).toBe(true);
    expect(interrupts(alert, 'none', me)).toBe(false);
  });

  it('a bot message with no card is not an alert', () => {
    expect(interrupts({ kind: 'bot', content: 'x' }, 'all', me)).toBe(false);
  });
});
