import { describe, expect, it } from 'vitest';
import { todayRows } from './todayList';

const at = (h: number, m = 0) => new Date(2026, 11, 31, h, m).toISOString();
const now = new Date(2026, 11, 31, 12, 30);

describe("a phone's Today tab", () => {
  it("lists today's meetings in order, each done, on now or to come", () => {
    const rows = todayRows(
      [
        { kind: 'busy', source: 'meeting', callId: 'd', title: 'Design review', status: 'scheduled', startsAt: at(15), endsAt: at(15, 45) },
        { kind: 'busy', source: 'meeting', callId: 's', title: 'Daily scrum', status: 'ended', startsAt: at(10), endsAt: at(10, 30) },
        { kind: 'busy', source: 'meeting', callId: 'p', title: 'Platform sync', status: 'active', startsAt: at(12, 18), endsAt: at(13) },
        { kind: 'focus', source: 'block', title: 'Focus', startsAt: at(13), endsAt: at(14) },
      ],
      now
    );
    expect(rows.map((r) => [r.item.title, r.state, r.hint])).toEqual([
      ['Daily scrum', 'done', '10:00 – 10:30 · done'],
      ['Platform sync', 'now', 'Now · 12 min in'],
      ['Design review', 'later', '3:00 – 3:45 PM'],
    ]);
    expect(rows[2].until).toBe('in 3 h');
  });
});
