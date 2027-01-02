import { format } from 'date-fns';
import { layerOf, meetingMissed, shortRange, type CalendarItem } from '@/features/calendar/layout';

export type TodayState = 'done' | 'now' | 'later';

export interface TodayRow {
  item: CalendarItem;
  state: TodayState;
  /** The line under the name: "10:00 – 10:30 · done", "Now · 12 min in", "3:00 – 3:45 PM". */
  hint: string;
  /** How long until it starts, for one to come: "in 3 h", "in 20 min". */
  until?: string;
}

function untilText(ms: number): string {
  const minutes = Math.max(1, Math.round(ms / 60_000));
  return minutes < 60 ? `in ${minutes} min` : `in ${Math.round(minutes / 60)} h`;
}

/**
 * Today's meetings for a phone's Today tab, as its board lists them: in order,
 * those over muted, the one on now with Join, the rest with how long until they start.
 */
export function todayRows(items: CalendarItem[], now: Date): TodayRow[] {
  const time = now.getTime();
  return items
    .filter((item) => layerOf(item) === 'meetings' && item.kind !== 'open' && !item.allDay)
    .sort((a, b) => new Date(a.startsAt).getTime() - new Date(b.startsAt).getTime())
    .map((item) => {
      const start = new Date(item.startsAt).getTime();
      const end = new Date(item.endsAt).getTime();
      const missed = item.source === 'meeting' && meetingMissed({ status: item.status, scheduledEnd: item.endsAt }, now);
      if (end <= time || missed || (item.status === 'ended' && end <= time)) {
        return { item, state: 'done' as const, hint: `${shortRange(item.startsAt, item.endsAt)} · ${missed ? 'missed' : 'done'}` };
      }
      if (start <= time) {
        const minutes = Math.max(0, Math.round((time - start) / 60_000));
        return { item, state: 'now' as const, hint: minutes < 1 ? 'Now' : `Now · ${minutes} min in` };
      }
      return {
        item,
        state: 'later' as const,
        hint: `${shortRange(item.startsAt, item.endsAt)} ${format(new Date(item.endsAt), 'a')}`,
        until: untilText(start - time),
      };
    });
}
