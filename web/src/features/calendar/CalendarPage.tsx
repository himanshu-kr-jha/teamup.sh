import { useCallback, useEffect, useMemo, useState } from 'react';
import { zoneLabel } from '@/shared/utils/zoneLabel';
import { keepPreviousData, useQuery, useQueryClient } from '@tanstack/react-query';
import { useSearchParams } from 'react-router-dom';
import { addDays, format, isSameDay, isToday, parse, isValid } from 'date-fns';
import { TriangleExclamationPoint, CalendarPlus, SquareCheckBig, ChevronLeft, ChevronRight, Eye, LoaderCircle, NotebookPen, TimerOff, TreePalm, PartyPopper } from 'lucide-react';
import type { AxiosError } from 'axios';
import { Button } from '@/shared/components/ui/button';
import { SearchSelect, type SelectOption } from '@/shared/components/SearchSelect';
import { usePeopleDirectory } from '@/shared/components/search/directory';
import { personFacts } from '@/shared/utils/peopleSearch';
import type { DayMark } from './dayMarks';
import { calendarApi, orgApi, tasksApi, type DueTask } from '@/shared/api/client';
import { apiErrorMessage } from '@/shared/api/errors';
import { cn } from '@/shared/utils/cn';
import { useAuth } from '@/features/auth/AuthProvider';
import { useWebSocket } from '@/features/websocket/WSProvider';
import { BlockDialog } from './BlockDialog';
import { CalendarGrid } from './CalendarGrid';
import { MonthGrid } from './MonthGrid';
import { EventDialog } from './EventDialog';
import { ScheduleDialog } from './ScheduleDialog';
import { GoogleCalendarButton } from './GoogleCalendar';
import { possessive, whoseCalendar, type CalendarGroup } from './people';
import {
  dayLabelKey,
  defaultSlot,
  withLiveEnds,
  rangeForDays,
  shiftDays,
  visibleDays,
  viewFrom,
  CALENDAR_VIEWS,
  type CalendarItem,
  type CalendarView,
} from './layout';

function useIsWide(): boolean {
  const [wide, setWide] = useState(() => window.matchMedia('(min-width: 768px)').matches);
  useEffect(() => {
    const query = window.matchMedia('(min-width: 768px)');
    const change = () => setWide(query.matches);
    query.addEventListener('change', change);
    return () => query.removeEventListener('change', change);
  }, []);
  return wide;
}

function readDate(value: string | null): Date {
  if (value) {
    const parsed = parse(value, 'yyyy-MM-dd', new Date());
    if (isValid(parsed)) return parsed;
  }
  return new Date();
}

function rangeTitle(days: Date[], view: CalendarView, anchor: Date): string {
  if (view === 'month') return format(anchor, 'MMMM yyyy');
  const first = days[0];
  const last = days[days.length - 1];
  if (days.length === 1) return format(first, 'EEE, MMM d, yyyy');
  if (first.getMonth() === last.getMonth()) return `${format(first, 'MMM d')} - ${format(last, 'd, yyyy')}`;
  if (first.getFullYear() === last.getFullYear()) return `${format(first, 'MMM d')} - ${format(last, 'MMM d, yyyy')}`;
  return `${format(first, 'MMM d, yyyy')} - ${format(last, 'MMM d, yyyy')}`;
}

type Slot = { start: Date; end: Date };

export function CalendarPage() {
  const { user } = useAuth();
  const { on } = useWebSocket();
  const queryClient = useQueryClient();
  const [params, setParams] = useSearchParams();
  const wide = useIsWide();
  const view: CalendarView = viewFrom(params.get('view'), wide);

  // What is on screen lives in the address, so a notification can link to a day
  // and a reload stays where it was.
  const anchor = useMemo(() => readDate(params.get('date')), [params]);

  const days = useMemo(() => visibleDays(anchor, view), [anchor, view]);
  const range = useMemo(() => rangeForDays(days), [days]);
  const timeZone = Intl.DateTimeFormat().resolvedOptions().timeZone;

  const setParam = useCallback(
    (changes: Record<string, string | null>) =>
      setParams(
        (current) => {
          const next = new URLSearchParams(current);
          for (const [key, value] of Object.entries(changes)) {
            if (value) next.set(key, value);
            else next.delete(key);
          }
          return next;
        },
        { replace: true }
      ),
    [setParams]
  );

  const { data: usersResponse } = useQuery({ queryKey: ['users'], queryFn: () => orgApi.listUsers() });
  const people = useMemo(
    () =>
      [...(usersResponse?.data ?? [])].sort((a: any, b: any) => (a.name ?? '').localeCompare(b.name ?? '')) as {
        id: string;
        name: string;
      }[],
    [usersResponse]
  );
  // Whose calendars besides your own you may open: the people you manage, by team
  // (decision 64). Nobody to offer means no picker at all.
  const { data: groupsResponse } = useQuery({
    queryKey: ['calendar-people'],
    queryFn: () => calendarApi.people().then((res) => res.data),
  });
  const groups: CalendarGroup[] = useMemo(() => groupsResponse ?? [], [groupsResponse]);
  const directory = usePeopleDirectory();
  const whoseOptions: SelectOption[] = useMemo(
    () => [
      { key: 'mine', value: user?.id ?? '', label: 'My calendar', facts: { primary: ['My calendar'] } },
      ...groups.flatMap((group) =>
        group.people.map((person) => {
          const about = directory.about(person.id);
          return {
            key: `${group.teamId ?? group.name}:${person.id}`,
            value: person.id,
            label: person.name,
            group: group.name,
            facts: personFacts({ name: person.name, email: about?.email, jobTitle: about?.jobTitle, teams: [...(about?.teams ?? []), group.name] }),
          };
        })
      ),
    ],
    [groups, user?.id, directory]
  );
  const whose = whoseCalendar(params.get('person'), user?.id, groups, people);
  const viewedId = whose.id;
  const own = whose.own;
  const viewedName = own ? 'your' : whose.name ? possessive(whose.name) : 'their';

  const { data, error, isPending, isFetching, refetch } = useQuery({
    queryKey: ['calendar', viewedId, range.from, range.to],
    queryFn: () => calendarApi.getWithDays({ userId: viewedId, from: range.from, to: range.to }),
    enabled: !!viewedId,
    placeholderData: keepPreviousData,
    staleTime: 15_000,
    refetchInterval: 60_000,
    // Not being allowed to see somebody's calendar does not change on asking again.
    retry: (count, err) => (err as AxiosError)?.response?.status !== 403 && count < 1,
  });
  const refused = (error as AxiosError | null)?.response?.status === 403;
  // Your own work, on the day it is due. Somebody else's calendar is their time,
  // and their tasks are on the board.
  const { data: dueData } = useQuery({
    queryKey: ['tasks', 'due', range.from, range.to],
    queryFn: () => tasksApi.due(range.from, range.to).then((res) => res.data.tasks),
    enabled: own,
    placeholderData: keepPreviousData,
    staleTime: 15_000,
  });
  const dueTasks: DueTask[] = useMemo(() => (own ? dueData ?? [] : []), [own, dueData]);
  const openMine = () => setParam({ person: null });
  const items: CalendarItem[] = useMemo(() => (refused ? [] : data?.items ?? []), [data, refused]);
  // Leave and holidays: whole days, drawn with the day rather than at a time.
  const marks: DayMark[] = useMemo(() => (refused ? [] : data?.days ?? []), [data, refused]);
  // Somebody else's leave says whose it is.
  const marksOf = own ? undefined : whose.name?.split(' ')[0];

  // Being invited or a meeting moving comes in as a notification. Nobody should
  // have to reload to see it on their calendar.
  useEffect(() => {
    const refresh = () => queryClient.invalidateQueries({ queryKey: ['calendar'] });
    const stops = [
      on('notification.new', (msg) => {
        const type = (msg.payload as { type?: string })?.type ?? '';
        if (type.startsWith('meeting.')) void refresh();
        if (type.startsWith('task.')) void queryClient.invalidateQueries({ queryKey: ['tasks', 'due'] });
      }),
      on('call.ended', () => void refresh()),
    ];
    return () => stops.forEach((stop) => stop());
  }, [on, queryClient]);

  const [now, setNow] = useState(() => new Date());
  useEffect(() => {
    const timer = setInterval(() => setNow(new Date()), 30_000);
    return () => clearInterval(timer);
  }, []);

  const [selected, setSelected] = useState<CalendarItem | null>(null);
  const [blockDialog, setBlockDialog] = useState<{ item: CalendarItem | null; slot: Slot; kind?: 'focus' | 'entry' } | null>(null);
  const [scheduleDialog, setScheduleDialog] = useState<{ item: CalendarItem | null; slot: Slot } | null>(null);

  // A meeting still going keeps growing between reads of the calendar.
  const liveItems = useMemo(() => withLiveEnds(items, now), [items, now]);
  const newBlock = (slot: Slot = defaultSlot(now)) => setBlockDialog({ item: null, slot });
  const newEntry = (slot: Slot = defaultSlot(now)) => setBlockDialog({ item: null, slot, kind: 'entry' });
  const newMeeting = (slot: Slot = defaultSlot(now)) => setScheduleDialog({ item: null, slot });

  return (
    <div className="flex h-full flex-col bg-background">
      <div className="shrink-0 space-y-2 border-b border-border px-3 py-2 md:px-6">
        <div className="flex flex-wrap items-center gap-x-3 gap-y-2">
          <h1 className="text-xl font-bold md:text-2xl">Calendar</h1>
          <div className="flex items-center gap-1">
            <Button
              variant="outline"
              size="icon"
              className="h-9 w-9"
              aria-label={`Previous ${view}`}
              onClick={() => setParam({ date: dayLabelKey(shiftDays(anchor, view, -1)) })}
            >
              <ChevronLeft className="h-4 w-4" />
            </Button>
            <Button variant="outline" size="sm" className="h-9" onClick={() => setParam({ date: null })}>
              Today
            </Button>
            <Button
              variant="outline"
              size="icon"
              className="h-9 w-9"
              aria-label={`Next ${view}`}
              onClick={() => setParam({ date: dayLabelKey(shiftDays(anchor, view, 1)) })}
            >
              <ChevronRight className="h-4 w-4" />
            </Button>
          </div>
          <ViewSwitch view={view} onChange={(next) => setParam({ view: next })} />
          <h2 className="text-sm font-medium tabular-nums md:text-base" aria-live="polite">
            {rangeTitle(days, view, anchor)}
          </h2>
          {isFetching && !isPending && (
            <LoaderCircle className="h-4 w-4 animate-spin text-muted-foreground" aria-label="Refreshing" />
          )}
          <div className="flex w-full flex-wrap items-center gap-2 md:ml-auto md:w-auto">
            {groups.length > 0 && (
              <div className="w-full min-w-0 md:w-56">
                {/* Somebody opened by a link may not be in the list, and is still named. */}
                <SearchSelect
                  value={viewedId}
                  onChange={(id) => setParam({ person: id === user?.id ? null : id })}
                  options={whoseOptions}
                  display={own ? 'My calendar' : whose.name ?? 'Somebody else'}
                  aria-label="Whose calendar"
                  searchPlaceholder="Search people"
                  className="h-9"
                />
              </div>
            )}
            {own && <GoogleCalendarButton outcome={params.get('google')} onOutcomeSeen={() => setParam({ google: null })} />}
            {own && (
              <Button variant="outline" size="sm" className="h-9" onClick={() => newEntry()}>
                <NotebookPen className="mr-1 h-4 w-4" aria-hidden="true" />
                Add entry
              </Button>
            )}
            {own && (
              <Button variant="outline" size="sm" className="h-9" onClick={() => newBlock()}>
                <TimerOff className="mr-1 h-4 w-4" aria-hidden="true" />
                Block time
              </Button>
            )}
            {!refused && (
              <Button size="sm" className="h-9" onClick={() => newMeeting()}>
                <CalendarPlus className="mr-1 h-4 w-4" aria-hidden="true" />
                Schedule
              </Button>
            )}
          </div>
        </div>

        {/* Whose calendar this is can never be in doubt, nor that it is only to be read. */}
        {!own && !refused && (
          <div
            className="flex min-w-0 items-center gap-2 rounded-md border border-primary/30 bg-primary/5 px-3 py-1.5 text-sm"
            data-testid="viewing-banner"
          >
            <Eye className="h-4 w-4 shrink-0 text-primary" aria-hidden="true" />
            {/* A long name wraps rather than cutting off "read-only" on a phone. */}
            <p className="break-anywhere min-w-0 flex-1">
              <span className="font-medium">{possessive(whose.name)} calendar</span>
              <span className="whitespace-nowrap text-muted-foreground">, read-only</span>
            </p>
            <Button variant="ghost" size="sm" className="h-7 shrink-0 px-2" onClick={openMine}>
              Back to mine
            </Button>
          </div>
        )}

        {/* On a phone only one day shows, so the rest of the week is a tap away here. */}
        {view === 'day' && <DayStrip anchor={anchor} now={now} onPick={(day) => setParam({ date: dayLabelKey(day) })} />}

        <div className="flex flex-wrap items-center gap-x-3 gap-y-1 text-xs text-muted-foreground">
          <span>Times in {zoneLabel(timeZone)}</span>
          <Legend />
        </div>
      </div>

      {refused ? (
        <div role="alert" className="flex shrink-0 flex-wrap items-center justify-center gap-3 border-b border-border bg-muted/50 px-3 py-3 text-sm">
          <TriangleExclamationPoint className="h-4 w-4 text-destructive" aria-hidden="true" />
          You can only see your own calendar and those of the people you manage.
          <Button variant="outline" size="sm" onClick={openMine}>
            Open my calendar
          </Button>
        </div>
      ) : error && !data ? (
        <div role="alert" className="flex shrink-0 flex-wrap items-center justify-center gap-3 border-b border-border bg-muted/50 px-3 py-3 text-sm">
          <TriangleExclamationPoint className="h-4 w-4 text-destructive" aria-hidden="true" />
          {apiErrorMessage(error, 'Could not load this calendar.')}
          <Button variant="outline" size="sm" onClick={() => refetch()}>
            Try again
          </Button>
        </div>
      ) : isPending ? (
        <div role="status" className="flex shrink-0 items-center justify-center gap-2 border-b border-border py-2 text-sm text-muted-foreground">
          <LoaderCircle className="h-4 w-4 animate-spin" aria-hidden="true" />
          Loading the calendar
        </div>
      ) : items.length === 0 && dueTasks.length === 0 && marks.length === 0 ? (
        <p className="shrink-0 border-b border-border bg-muted/40 px-3 py-1.5 text-xs text-muted-foreground md:px-6">
          {own
            ? view === 'month'
              ? 'Nothing this month. Open a day to block time or open it for meetings.'
              : `Nothing on this ${view}. Click a time to block it or open it for meetings.`
            : `Nothing on ${viewedName} calendar ${view === 'month' ? 'this month' : `this ${view}`}.`}
        </p>
      ) : null}

      {/* An empty grid would read as somebody with nothing on. */}
      {refused ? null : view === 'month' ? (
        <MonthGrid
          days={days}
          anchor={anchor}
          items={liveItems}
          dueTasks={dueTasks}
          marks={marks}
          marksOf={marksOf}
          now={now}
          onSelect={setSelected}
          onOpenDay={(day) => setParam({ view: 'day', date: dayLabelKey(day) })}
        />
      ) : (
        <CalendarGrid
          days={days}
          items={liveItems}
          dueTasks={dueTasks}
          marks={marks}
          marksOf={marksOf}
          now={now}
          view={view}
          onSelect={setSelected}
          // Somebody else's calendar is only to be read.
          onEmptyClick={own ? newBlock : undefined}
          emptyClickLabel={own ? 'Block this time' : undefined}
        />
      )}

      {selected && (
        <EventDialog
          item={selected}
          own={own}
          now={now}
          people={people}
          onClose={() => setSelected(null)}
          onEditBlock={(item) => {
            setSelected(null);
            setBlockDialog({ item, slot: { start: new Date(item.startsAt), end: new Date(item.endsAt) } });
          }}
          onEditMeeting={(item) => {
            setSelected(null);
            setScheduleDialog({ item, slot: { start: new Date(item.startsAt), end: new Date(item.endsAt) } });
          }}
        />
      )}

      <BlockDialog
        open={!!blockDialog}
        item={blockDialog?.item ?? null}
        slot={blockDialog?.slot ?? null}
        startKind={blockDialog?.kind}
        onOpenChange={(open) => !open && setBlockDialog(null)}
      />
      <ScheduleDialog
        open={!!scheduleDialog}
        item={scheduleDialog?.item ?? null}
        slot={scheduleDialog?.slot ?? null}
        people={people}
        startWith={own ? [] : [viewedId]}
        onOpenChange={(open) => !open && setScheduleDialog(null)}
      />
    </div>
  );
}

const VIEW_LABELS: Record<CalendarView, string> = { month: 'Month', week: 'Week', day: 'Day' };

/** Month, week or day; kept in the address with the date. */
function ViewSwitch({ view, onChange }: { view: CalendarView; onChange: (view: CalendarView) => void }) {
  return (
    <div className="flex rounded-md border border-input p-0.5" role="group" aria-label="View">
      {CALENDAR_VIEWS.map((v) => (
        <button
          key={v}
          type="button"
          aria-pressed={view === v}
          onClick={() => onChange(v)}
          className={cn(
            'h-8 rounded px-2.5 text-sm font-medium transition-colors',
            view === v ? 'bg-primary text-primary-foreground' : 'text-muted-foreground hover:bg-accent hover:text-foreground'
          )}
        >
          {VIEW_LABELS[v]}
        </button>
      ))}
    </div>
  );
}

function Legend() {
  return (
    <span className="flex flex-wrap items-center gap-x-3">
      <span className="flex items-center gap-1">
        <span className="h-2.5 w-2.5 rounded-sm bg-primary/70" aria-hidden="true" />
        Busy
      </span>
      <span className="flex items-center gap-1">
        <span className="h-2.5 w-2.5 rounded-sm bg-amber-500/80" aria-hidden="true" />
        Focus
      </span>
      <span className="flex items-center gap-1">
        <span className="h-2.5 w-2.5 rounded-sm bg-emerald-500/50" aria-hidden="true" />
        Open
      </span>
      <span className="flex items-center gap-1">
        <span className="h-2.5 w-2.5 rounded-sm bg-violet-500/80" aria-hidden="true" />
        Entry
      </span>
      <span className="flex items-center gap-1">
        <span className="h-2.5 w-2.5 rounded-sm bg-sky-500/80" aria-hidden="true" />
        Google
      </span>
      <span className="flex items-center gap-1">
        <span className="h-2.5 w-2.5 rounded-sm border border-dashed border-primary" aria-hidden="true" />
        Invited
      </span>
      <span className="flex items-center gap-1">
        <span className="h-2.5 w-2.5 rounded-sm border border-dashed border-muted-foreground opacity-60" aria-hidden="true" />
        <span className="line-through">Declined</span>
      </span>
      <span className="flex items-center gap-1">
        <SquareCheckBig className="h-3 w-3" aria-hidden="true" />
        Task due
      </span>
      <span className="flex items-center gap-1">
        <TreePalm className="h-3 w-3 text-slate-500" aria-hidden="true" />
        Leave
      </span>
      <span className="flex items-center gap-1">
        <PartyPopper className="h-3 w-3 text-pink-600 dark:text-pink-400" aria-hidden="true" />
        Holiday
      </span>
    </span>
  );
}

function DayStrip({ anchor, now, onPick }: { anchor: Date; now: Date; onPick: (day: Date) => void }) {
  const week = visibleDays(anchor, 'week');
  return (
    <div className="grid grid-cols-7 gap-1" role="group" aria-label="Days of this week">
      {week.map((day) => {
        const chosen = isSameDay(day, anchor);
        return (
          <button
            key={dayLabelKey(day)}
            type="button"
            aria-pressed={chosen}
            aria-label={format(addDays(day, 0), 'EEEE, MMMM d')}
            onClick={() => onPick(day)}
            className={cn(
              'flex flex-col items-center rounded-md py-1 text-xs transition-colors',
              chosen ? 'bg-primary text-primary-foreground' : 'hover:bg-accent',
              !chosen && isSameDay(day, now) && 'font-semibold text-primary',
              !chosen && !isToday(day) && 'text-muted-foreground'
            )}
          >
            <span className="text-[10px] uppercase">{format(day, 'EEEEE')}</span>
            <span className="tabular-nums">{format(day, 'd')}</span>
          </button>
        );
      })}
    </div>
  );
}
