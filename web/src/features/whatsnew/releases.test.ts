import { describe, expect, it } from 'vitest';
import { forServer, LATEST, RELEASES, unseen } from './releases';

describe("what's new", () => {
  it('lists updates newest first, each with its own id and something in it', () => {
    const ids = RELEASES.map((r) => r.id);
    expect(new Set(ids).size).toBe(ids.length);
    expect([...ids].sort().reverse()).toEqual(ids);
    expect(LATEST).toBe(ids[0]);
    for (const r of RELEASES) {
      expect(r.id).toMatch(/^\d{4}-\d{2}-\d{2}(-[a-z0-9]{1,10})?$/);
      expect(r.changes.length).toBeGreaterThan(0);
    }
  });

  // Drive stage 2, MF-35: What's new gains an area drive and an entry for My files.
  it('tells people about Drive under its own area, with a link to it', () => {
    const drive = RELEASES.flatMap((r) => r.changes).filter((c) => c.area === 'drive');
    expect(drive.length).toBeGreaterThan(0);
    expect(drive.some((c) => c.link === '/drive')).toBe(true);
  });

  // Mail stage 10: bringing old mail in and taking it out.
  it('tells people how to bring old mail in and take it out, and the administrators about the export', () => {
    const newest = RELEASES[0].changes.filter((c) => c.area === 'mail');
    const text = newest.map((c) => `${c.title} ${c.body}`).join(' ');
    expect(text).toMatch(/old mail/i);
    expect(text).toMatch(/Other folders/);
    expect(text).toMatch(/Download my mail/);
    expect(newest.some((c) => c.permission === 'mail.access' && /export/i.test(c.title))).toBe(true);
  });

  // TeamUp Mail reaches main as one announcement, newer than anything main said before it, so
  // everybody who has seen main's latest is shown it once.
  it('announces TeamUp Mail as the newest update, with every mail change in it', () => {
    expect(LATEST).toBe('2027-01-01-mail');
    expect(RELEASES[0].title).toBe('TeamUp Mail');
    expect(unseen('2027-01-01-chat').map((r) => r.id)).toEqual(['2027-01-01-mail']);
    // No mail change is left in an older release, where somebody past it would never see it.
    expect(RELEASES.slice(1).flatMap((r) => r.changes).filter((c) => c.area === 'mail')).toEqual([]);
  });

  it('shows what came since somebody last looked, and only the newest to somebody who never has', () => {
    expect(unseen(LATEST)).toEqual([]);
    expect(unseen(null).map((r) => r.id)).toEqual([LATEST]);
    const older = RELEASES[RELEASES.length - 1].id;
    expect(unseen(older).map((r) => r.id)).toEqual(RELEASES.slice(0, -1).map((r) => r.id));
  });

  // Mail off: a server without the mail engine does not announce Mail.
  it('tells nothing about Mail on a server without it, and drops entries left empty', () => {
    const off = forServer(RELEASES, { mail: false });
    const changes = off.flatMap((r) => r.changes);
    expect(changes.some((c) => c.area === 'mail' || c.needs === 'mail')).toBe(false);
    expect(changes.some((c) => /mailbox|TeamUp Mail/i.test(`${c.title} ${c.body}`) && c.area === 'mail')).toBe(false);
    expect(off.every((r) => r.changes.length > 0)).toBe(true);
    // No heading and no sentence names Mail, and the 1 January release is about meetings there.
    expect(off.map((r) => r.title).filter((t) => /mail/i.test(t))).toEqual([]);
    expect(off.flatMap((r) => r.changes).filter((c) => /TeamUp Mail|mailbox/i.test(`${c.title} ${c.body}`))).toEqual([]);
    expect(off.find((r) => r.id === '2027-01-01-mail')?.title).toBe('Meeting guests');
    expect(forServer(RELEASES, { mail: true })[0].title).toBe('TeamUp Mail');
    // Everything else is still there, and nothing is lost where Mail runs.
    expect(off.length).toBeGreaterThan(0);
    expect(forServer(RELEASES, { mail: true })).toEqual(RELEASES);
    const only: Parameters<typeof forServer>[0] = [{ id: '2099-01-01', date: '2099-01-01', title: 'x', changes: [{ area: 'mail', title: 't', body: 'b' }] }];
    expect(forServer(only, { mail: false })).toEqual([]);
  });
});
