import { describe, expect, it } from 'vitest';
import { aliasPeopleProblem, canWrite, cleanLocalPart, fromChoices, handledLine, isOwn, mayAnswer, mayTidy, newMessageBox, ownUnread } from './shared';

describe('handledLine', () => {
  it('says who replied and when', () => {
    const at = new Date(2026, 11, 23, 14, 5).toISOString();
    expect(handledLine({ state: 'replied', byName: 'Asha Patel', at })).toBe('Replied by Asha Patel, 14:05');
  });
  it('says who marked it handled', () => {
    expect(handledLine({ state: 'handled', byName: 'Ravi Kumar', at: '2026-12-23T09:00:00Z' })).toBe('Handled by Ravi Kumar');
  });
  it('says nothing when nobody has', () => {
    expect(handledLine(null)).toBe('');
    expect(handledLine(undefined)).toBe('');
  });
  it('drops a time it cannot read', () => {
    expect(handledLine({ state: 'replied', byName: 'Asha Patel', at: 'soon' })).toBe('Replied by Asha Patel');
  });
});

describe('mayAnswer', () => {
  it('is always so in the own mailbox', () => {
    expect(mayAnswer({ id: 'a', kind: 'personal' })).toBe(true);
    expect(mayAnswer({ id: 'a' })).toBe(true);
  });
  it('needs a reply grant in a shared inbox', () => {
    expect(mayAnswer({ id: 's', kind: 'shared', role: 'read' })).toBe(false);
    expect(mayAnswer({ id: 's', kind: 'shared', role: 'reply' })).toBe(true);
  });
  it('is not so for a box that is not there', () => {
    expect(mayAnswer(undefined)).toBe(false);
  });
});

describe('fromChoices', () => {
  const boxes = [
    { id: 'a', address: 'asha@x.test' },
    { id: 's1', address: 'orders@x.test', kind: 'shared' as const, role: 'reply' as const },
    { id: 's2', address: 'info@x.test', kind: 'shared' as const, role: 'read' as const },
  ];
  it('adds the shared addresses the person may reply as, and only those', () => {
    expect(fromChoices(['asha@x.test'], boxes)).toEqual(['asha@x.test', 'orders@x.test']);
  });
  it('never lists an address twice', () => {
    expect(fromChoices(['asha@x.test', 'Orders@x.test'], boxes)).toEqual(['asha@x.test', 'Orders@x.test']);
  });
});

describe('ownUnread', () => {
  const counts = {
    total: 9,
    boxes: [
      { id: 'a', unread: 2 },
      { id: 's', unread: 7 },
    ],
  };
  it('counts only the own mailbox', () => {
    expect(ownUnread(counts, 'a')).toBe(2);
  });
  it('counts nothing without an own mailbox, never a shared inbox', () => {
    expect(ownUnread(counts, undefined)).toBe(0);
    expect(ownUnread(undefined, 'a')).toBe(0);
    expect(ownUnread({ total: 7 }, 'a')).toBe(0);
  });
});

describe('aliasPeopleProblem', () => {
  it('needs somebody, each once', () => {
    expect(aliasPeopleProblem([])).toBe('Choose at least one person.');
    expect(aliasPeopleProblem(['a', 'a'])).toBe('Each person may be added only once.');
    expect(aliasPeopleProblem(['a', 'b'])).toBe('');
  });
});

describe('cleanLocalPart', () => {
  it('trims and lowers', () => expect(cleanLocalPart('  Orders ')).toBe('orders'));
  it('refuses an at sign or a space', () => {
    expect(cleanLocalPart('a@b')).toBe('');
    expect(cleanLocalPart('a b')).toBe('');
  });
});

describe('where a new message is written', () => {
  const own = { id: 'a', kind: 'personal' as const };
  const orders = { id: 'o', kind: 'shared' as const, role: 'reply' as const, address: 'orders@x.test' };
  const help = { id: 'h', kind: 'shared' as const, role: 'read' as const, address: 'help@x.test' };
  it('in a shared inbox the person may reply from: there, so it goes from its address', () => {
    expect(newMessageBox(orders, [own, orders, help])).toBe(orders);
  });
  it("anywhere else: in the person's own mailbox", () => {
    expect(newMessageBox(help, [own, orders, help])).toBe(own);
    expect(newMessageBox(own, [own, orders, help])).toBe(own);
  });
  it('without an own mailbox: a shared inbox they may reply from, or nowhere', () => {
    expect(newMessageBox(help, [orders, help])).toBe(orders);
    expect(newMessageBox(help, [help])).toBeUndefined();
  });
  it('can write only with an own mailbox or a reply grant', () => {
    expect(canWrite([help])).toBe(false);
    expect(canWrite([help, orders])).toBe(true);
    expect(canWrite([own])).toBe(true);
  });
});

describe('boxes opened for reading', () => {
  const access = { id: 'x', kind: 'access' as const };
  const left = { id: 'l', kind: 'left' as const };
  it('are never the own mailbox, and nobody writes in them or tidies an audited one', () => {
    expect(isOwn({ id: 'a', kind: 'personal' })).toBe(true);
    expect(isOwn({ id: 'a' })).toBe(true);
    expect(isOwn(access)).toBe(false);
    expect(isOwn(left)).toBe(false);
    expect(mayAnswer(access)).toBe(false);
    expect(mayAnswer(left)).toBe(false);
    expect(mayTidy(access)).toBe(false);
    expect(mayTidy(left)).toBe(true);
  });
  it('do not make Compose appear and are not the place for a new message', () => {
    expect(canWrite([access, left])).toBe(false);
    expect(canWrite([access, { id: 'a', kind: 'personal' }])).toBe(true);
    expect(newMessageBox(access, [access, { id: 'a', kind: 'personal' }])?.id).toBe('a');
    expect(newMessageBox(access, [access, left])).toBeUndefined();
  });
});
