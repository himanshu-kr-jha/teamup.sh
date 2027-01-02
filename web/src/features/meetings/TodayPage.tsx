import { useMemo } from 'react';
import { useQuery } from '@tanstack/react-query';
import { Link, useNavigate } from 'react-router-dom';
import { addDays, format, startOfDay } from 'date-fns';
import { NotebookPen } from 'lucide-react';
import { Button } from '@teamup/ui/button';
import { SkeletonRows } from '@teamup/ui/skeleton';
import { calendarApi } from '@/shared/api/client';
import { useAuth } from '@/features/auth/AuthProvider';
import { readsNotes } from '@/shared/permissions';
import { useNow } from '@/shared/hooks/useNow';
import { cn } from '@/shared/utils/cn';
import { useJoinStanding } from '@/features/calls/standing/StandingMeetings';
import { itemKey, itemLabel, joinTarget, type CalendarItem } from '@/features/calendar/layout';
import { MeetingsActions } from './MeetingsPage';
import { CallNow } from './CallNow';
import { ScheduleButton } from './ScheduleButton';
import { todayRows } from './todayList';
import '@/features/calendar/calendar.css';

/**
 * A phone's Today tab (board PhoneMeetings): today's meetings in a list, the
 * one on now tinted with Join, those over with their notes.
 */
export function TodayPage() {
  const { user } = useAuth();
  const now = useNow();
  const navigate = useNavigate();
  const { joinStanding, joining } = useJoinStanding();
  const notes = readsNotes(user);
  const day = startOfDay(now);
  const from = day.toISOString();
  const to = addDays(day, 1).toISOString();
  const { data, isPending } = useQuery({
    queryKey: ['calendar', user?.id, from, to],
    queryFn: () => calendarApi.getWithDays({ userId: user?.id, from, to }),
    enabled: !!user?.id,
    staleTime: 15_000,
    refetchInterval: 60_000,
  });
  const rows = useMemo(() => todayRows(data?.items ?? [], now), [data, now]);

  const join = (item: CalendarItem) => {
    const target = joinTarget(item, now);
    if (!target) return;
    if (target.type === 'call') navigate(`/calls/${target.callId}`, { state: { join: true } });
    else void joinStanding(target.standingMeetingId);
  };

  return (
    <div className="h-full overflow-y-auto">
      <MeetingsActions>
        <CallNow />
        <ScheduleButton />
      </MeetingsActions>
      <h2 className="px-4 pb-2 pt-4 text-caption font-semibold text-muted-foreground">{format(now, 'EEEE, MMM d')}</h2>
      {isPending ? (
        <SkeletonRows rows={4} label="Loading today" />
      ) : rows.length === 0 ? (
        <p className="px-4 py-6 text-small text-muted-foreground">Nothing on today.</p>
      ) : (
        <ul aria-label="Today's meetings">
          {rows.map(({ item, state, hint, until }, i) => {
            const target = state === 'now' ? joinTarget(item, now) : null;
            const notesLink = state === 'done' && notes && item.callId && item.status === 'ended' ? `/calls/${item.callId}/minutes` : null;
            return (
              <li
                key={itemKey(item, i)}
                data-testid="today-row"
                data-state={state}
                className={cn('flex min-h-[66px] items-center gap-3 border-b border-border px-4 py-3', state === 'now' && 'bg-success-subtle/60')}
              >
                <span
                  className={cn(
                    'w-[3px] self-stretch rounded-full',
                    state === 'done' ? 'bg-border' : state === 'now' ? 'bg-success' : 'bg-success/40'
                  )}
                  aria-hidden="true"
                />
                <span className="min-w-0 flex-1">
                  <span className={cn('block truncate text-body font-semibold', state === 'done' ? 'text-muted-foreground' : 'text-foreground')}>
                    {itemLabel(item)}
                  </span>
                  <span className="block truncate text-small tabular-nums text-muted-foreground">{hint}</span>
                </span>
                {target ? (
                  <Button className="h-9 shrink-0 rounded-full bg-success px-5 text-success-foreground hover:bg-success/90" disabled={joining !== null} onClick={() => join(item)}>
                    Join
                  </Button>
                ) : notesLink ? (
                  <Link
                    to={notesLink}
                    aria-label={`Notes of ${itemLabel(item)}`}
                    className="grid size-9 shrink-0 place-items-center rounded-md text-[var(--calendar-entry)] hover:bg-accent focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring"
                  >
                    <NotebookPen className="size-5" aria-hidden="true" />
                  </Link>
                ) : until ? (
                  <span className="shrink-0 text-caption text-muted-foreground">{until}</span>
                ) : null}
              </li>
            );
          })}
        </ul>
      )}
    </div>
  );
}
