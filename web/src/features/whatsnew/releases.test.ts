import { describe, expect, it } from 'vitest';
import { LATEST, RELEASES, unseen } from './releases';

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
    // The newest release that speaks of mail: main's own updates may come out the same day.
    const newest = RELEASES.find((r) => r.changes.some((c) => c.area === 'mail'))!.changes.filter((c) => c.area === 'mail');
    const text = newest.map((c) => `${c.title} ${c.body}`).join(' ');
    expect(text).toMatch(/old mail/i);
    expect(text).toMatch(/Other folders/);
    expect(text).toMatch(/Download my mail/);
    expect(newest.some((c) => c.permission === 'mail.access' && /export/i.test(c.title))).toBe(true);
  });

  it('shows what came since somebody last looked, and only the newest to somebody who never has', () => {
    expect(unseen(LATEST)).toEqual([]);
    expect(unseen(null).map((r) => r.id)).toEqual([LATEST]);
    const older = RELEASES[RELEASES.length - 1].id;
    expect(unseen(older).map((r) => r.id)).toEqual(RELEASES.slice(0, -1).map((r) => r.id));
  });
});
