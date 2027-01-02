import { useCallback, useEffect, useMemo, useState } from 'react';
import { zoneLabel } from '@/shared/utils/zoneLabel';
import { keepPreviousData, useQuery, useQueryClient } from '@tanstack/react-query';
import { useNavigate, useSearchParams } from 'react-router-dom';
import { useJoinStanding } from '@/features/calls/standing/StandingMeetings';
import { addDays, format, isSameDay, parse, isValid } from 'date-fns';
import { TriangleExclamationPoint, ChevronDown, ChevronLeft, ChevronRight, Eye, LoaderCircle } from 'lucide-react';
import { Sheet, SheetContent } from '@teamup/ui/sheet';
import { LayerList, MiniMonth, useHiddenLayers } from './CalendarSide';
import { marksOn } from './dayMarks';
import type { AxiosError } from 'axios';
import { Button, IconButton } from '@teamup/ui/button';
import { useDelayedFlag } from '@teamup/ui/skeleton';
import { useMediaQuery } from '@/shared/hooks/useMediaQuery';
import { MeetingsActions } from '@/features/meetings/MeetingsPage';
import { CallNow } from '@/features/meetings/CallNow';
import { CreateMenu } from './CreateMenu';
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
  layerOf,
  rangeTitle,
  type CalendarItem,
  joinTarget,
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

type Slot = { start: Date; end: Date };

export function CalendarPage() {
  const { user } = useAuth();
  const { on } = useWebSocket();
  const queryClient = useQueryClient();
  const [params, setParams] = useSearchParams();
  const wide = useIsWide();
  const navigate = useNavigate();
  const { joinStanding } = useJoinStanding();
  const joinFromGrid = (item: CalendarItem) => {
    const target = joinTarget(item, new Date());
    if (target?.type === 'call') navigate(`/calls/${target.callId}`, { state: { join: true } });
    else if (target?.type === 'standing') void joinStanding(target.standingMeetingId);
  };
  // The left column, from a laptop up.
  const columnShown = useMediaQuery('(min-width: 1024px)');
  const view: CalendarView = viewFrom(params.get('view'), wide);

  // What is on screen lives in the address, so a notification can link to a day
  // and a reload stays where it was.
  const anchor = useMemo(() => readDate(params.get('date')), [params]);

  const days = useMemo(() => visibleDays(anchor, view), [anchor, view]);
  // A phone's day asks for its whole week, so the strip of days can mark those with something on.
  const range = useMemo(() => rangeForDays(view === 'day' && !wide ? visibleDays(anchor, 'week') : days), [days, view, wide, anchor]);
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
  const [hiddenLayers, setLayer] = useHiddenLayers();
  const dueTasks: DueTask[] = useMemo(() => (own && !hiddenLayers.has('tasks') ? dueData ?? [] : []), [own, dueData, hiddenLayers]);
  const openMine = () => setParam({ person: null });
  const allItems: CalendarItem[] = useMemo(() => (refused ? [] : data?.items ?? []), [data, refused]);
  const items: CalendarItem[] = useMemo(() => allItems.filter((item) => !hiddenLayers.has(layerOf(item))), [allItems, hiddenLayers]);
  // Leave and holidays: whole days, drawn with the day rather than at a time.
  const marks: DayMark[] = useMemo(() => (refused || hiddenLayers.has('leave') ? [] : data?.days ?? []), [data, refused, hiddenLayers]);
  // What is on the days showing: a phone's day has its whole week to hand.
  const shownItems = useMemo(() => items.filter((item) => days.some((day) => itemOnDay(item, day))), [items, days]);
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
  // Where the meeting clicked is on screen: the event box opens beside it.
  const [anchorBox, setAnchorBox] = useState<DOMRect | null>(null);
  const select = (item: CalendarItem) => {
    const active = document.activeElement;
    setAnchorBox(active instanceof HTMLElement && active.closest('main') ? active.getBoundingClientRect() : null);
    setSelected(item);
  };
  const [optionsOpen, setOptionsOpen] = useState(() => !wide && !!params.get('google'));
  const [blockDialog, setBlockDialog] = useState<{ item: CalendarItem | null; slot: Slot; kind?: 'focus' | 'entry' } | null>(null);
  const [scheduleDialog, setScheduleDialog] = useState<{ item: CalendarItem | null; slot: Slot } | null>(null);

  // A meeting still going keeps growing between reads of the calendar.
  const liveItems = useMemo(() => withLiveEnds(items, now), [items, now]);
  const newBlock = (slot: Slot = defaultSlot(now)) => setBlockDialog({ item: null, slot });
  const newEntry = (slot: Slot = defaultSlot(now)) => setBlockDialog({ item: null, slot, kind: 'entry' });
  const newMeeting = (slot: Slot = defaultSlot(now)) => setScheduleDialog({ item: null, slot });

  const whosePicker = groups.length > 0 && (
    // Somebody opened by a link may not be in the list, and is still named.
    <SearchSelect
      value={viewedId}
      onChange={(id) => setParam({ person: id === user?.id ? null : id })}
      options={whoseOptions}
      display={own ? 'My calendar' : whose.name ?? 'Somebody else'}
      aria-label="Whose calendar"
      searchPlaceholder="Search people"
      className="h-9"
    />
  );
  // One of each, in the left column on a laptop or over the grid below one: the
  // Google button also answers Google's sign-in return, which must happen once.
  const google = own && <GoogleCalendarButton outcome={params.get('google')} onOutcomeSeen={() => setParam({ google: null })} />;
  const create = refused ? null : (
    <CreateMenu
      onMeeting={() => newMeeting()}
      onBlock={own ? () => newBlock() : undefined}
      onEntry={own ? () => newEntry() : undefined}
      className="w-full"
    />
  );

  return (
    <div className="flex h-full min-h-0">
      <MeetingsActions>
        <CallNow />
      </MeetingsActions>

      {/* The left column: the main button, whose calendar, Google and what each colour means. */}
      <aside
        aria-label="Calendar options"
        className="hidden w-[280px] shrink-0 flex-col gap-5 overflow-y-auto border-r border-border p-4 lg:flex"
      >
        {create}
        <MiniMonth anchor={anchor} shown={days} now={now} onPick={(day) => setParam({ date: dayLabelKey(day) })} />
        {columnShown && (whosePicker || google) && (
          <div className="flex flex-col gap-2">
            {whosePicker}
            {google}
          </div>
        )}
        <section aria-labelledby="calendar-show">
          {/* A label for the list, not a heading: the date range is the heading under Meetings. */}
          <p id="calendar-show" className="mb-1 text-caption font-semibold text-muted-foreground">
            Show
          </p>
          <LayerList hidden={hiddenLayers} onChange={setLayer} />
        </section>
        <p className="text-caption text-muted-foreground">Times in {zoneLabel(timeZone)}</p>
      </aside>

      <div className="relative flex min-w-0 flex-1 flex-col">
        <div className={cn('shrink-0 border-b border-border', wide ? 'space-y-2 px-4 py-3 lg:px-5' : 'space-y-1 px-4 pb-1 pt-2')}>
          {wide ? (
            <div className="flex flex-wrap items-center gap-x-2.5 gap-y-2">
              <Button variant="outline" className="h-[34px] px-3.5" onClick={() => setParam({ date: null })}>
                Today
              </Button>
              <div className="flex items-center">
                <IconButton label={`Previous ${view}`} onClick={() => setParam({ date: dayLabelKey(shiftDays(anchor, view, -1)) })}>
                  <ChevronLeft aria-hidden="true" />
                </IconButton>
                <IconButton label={`Next ${view}`} onClick={() => setParam({ date: dayLabelKey(shiftDays(anchor, view, 1)) })}>
                  <ChevronRight aria-hidden="true" />
                </IconButton>
              </div>
              <h2 className="ml-1 min-w-0 text-section font-bold tabular-nums" aria-live="polite">
                {rangeTitle(days, view, anchor, now)}
              </h2>
              {isFetching && !isPending && (
                <LoaderCircle className="size-4 animate-spin text-muted-foreground" aria-label="Refreshing" />
              )}
              <ViewSwitch view={view} onChange={(next) => setParam({ view: next })} className="ml-auto" />
            </div>
          ) : (
            // A phone, as its board: the month, then Today and the view as round buttons.
            <div className="flex items-center gap-2">
              <h2 className="min-w-0 flex-1 truncate text-page font-bold leading-tight tracking-tight" aria-live="polite">
                {format(view === 'month' ? anchor : days[0] ?? anchor, 'MMMM')}
              </h2>
              {isFetching && !isPending && (
                <LoaderCircle className="size-4 animate-spin text-muted-foreground" aria-label="Refreshing" />
              )}
              <Button variant="outline" className="h-9 rounded-full px-4 font-semibold" onClick={() => setParam({ date: null })}>
                Today
              </Button>
              <Button
                variant="outline"
                className="h-9 gap-1 rounded-full px-3.5 font-semibold"
                aria-label={`View: ${VIEW_LABELS[view]}`}
                aria-haspopup="dialog"
                onClick={() => setOptionsOpen(true)}
              >
                {VIEW_LABELS[view]}
                <ChevronDown className="!size-3.5" aria-hidden="true" />
              </Button>
            </div>
          )}

          {/* A tablet has no left column: whose calendar and Google come here. A phone has them in its view sheet. */}
          {wide && !columnShown && (whosePicker || google) && (
            <div className="flex flex-wrap items-center gap-2">
              {whosePicker && <div className="w-full min-w-0 sm:w-56">{whosePicker}</div>}
              {google}
            </div>
          )}

          {/* Whose calendar this is can never be in doubt, nor that it is only to be read. */}
          {!own && !refused && (
            <div
              className="flex min-w-0 items-center gap-2 rounded-md bg-primary-subtle px-3 py-1.5 text-small text-primary-subtle-foreground"
              data-testid="viewing-banner"
            >
              <Eye className="size-4 shrink-0" aria-hidden="true" />
              {/* A long name wraps rather than cutting off "read-only" on a phone. */}
              <p className="break-anywhere min-w-0 flex-1">
                <span className="font-medium">{possessive(whose.name)} calendar</span>
                <span className="whitespace-nowrap">, read-only</span>
              </p>
              <Button variant="ghost" size="sm" className="h-7 shrink-0 px-2" onClick={openMine}>
                Back to mine
              </Button>
            </div>
          )}

          {/* On a phone only one day shows, so the rest of the week is a tap away here. */}
          {view === 'day' && (
            <DayStrip anchor={anchor} now={now} items={items} onPick={(day) => setParam({ date: dayLabelKey(day) })} />
          )}
        </div>

        {/* The board's hint: tomorrow is a holiday. */}
        {!wide && view === 'day' && <HolidayHint marks={marks} day={anchor} />}

        {refused ? (
          <div role="alert" className="flex shrink-0 flex-wrap items-center justify-center gap-3 border-b border-border bg-muted/50 px-3 py-3 text-small">
            <TriangleExclamationPoint className="size-4 text-destructive" aria-hidden="true" />
            You can only see your own calendar and those of the people you manage.
            <Button variant="outline" size="sm" onClick={openMine}>
              Open my calendar
            </Button>
          </div>
        ) : error && !data ? (
          <div role="alert" className="flex shrink-0 flex-wrap items-center justify-center gap-3 border-b border-border bg-muted/50 px-3 py-3 text-small">
            <TriangleExclamationPoint className="size-4 text-destructive" aria-hidden="true" />
            {apiErrorMessage(error, 'Could not load this calendar.')}
            <Button variant="outline" size="sm" onClick={() => refetch()}>
              Try again
            </Button>
          </div>
        ) : isPending ? (
          <LoadingLine />
        ) : shownItems.length === 0 && dueTasks.length === 0 && marks.length === 0 ? (
          <p className="shrink-0 border-b border-border bg-muted/40 px-3 py-1.5 text-caption text-muted-foreground md:px-4">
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
          onSelect={select}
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
          selected={selected}
          onSelect={select}
          compact={!wide}
          // Join from the block of the meeting on now, on your own calendar.
          onJoin={own ? joinFromGrid : undefined}
          // Somebody else's calendar is only to be read.
          onEmptyClick={own ? newBlock : undefined}
          emptyClickLabel={own ? 'Block this time' : undefined}
        />
      )}

        {/* On a phone the main button is a round + over the day, clear of the tabs below. */}
        {!refused && (
          <div className="pointer-events-none absolute bottom-4 right-4 z-20 lg:hidden">
            <CreateMenu
              variant="fab"
              className="pointer-events-auto"
              onMeeting={() => newMeeting()}
              onBlock={own ? () => newBlock() : undefined}
              onEntry={own ? () => newEntry() : undefined}
            />
          </div>
        )}
      </div>

      {selected && (
        <EventDialog
          item={selected}
          own={own}
          now={now}
          people={people}
          anchor={anchorBox}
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

      {!wide && (
        <Sheet open={optionsOpen} onOpenChange={setOptionsOpen}>
          <SheetContent side="bottom" title="Calendar view" className="gap-4 p-4">
            <ViewSwitch
              view={view}
              onChange={(next) => {
                setParam({ view: next });
                setOptionsOpen(false);
              }}
              className="grid w-full grid-cols-3"
            />
            {(whosePicker || google) && (
              <div className="flex flex-col gap-2">
                {whosePicker}
                {google}
              </div>
            )}
            <section aria-labelledby="calendar-show-phone">
              <p id="calendar-show-phone" className="mb-1 text-caption font-semibold text-muted-foreground">
                Show
              </p>
              <LayerList hidden={hiddenLayers} onChange={setLayer} />
            </section>
            <p className="text-caption text-muted-foreground">Times in {zoneLabel(timeZone)}</p>
          </SheetContent>
        </Sheet>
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

/** Day, week or month; kept in the address with the date. */
function ViewSwitch({ view, onChange, className }: { view: CalendarView; onChange: (view: CalendarView) => void; className?: string }) {
  const order: CalendarView[] = ['day', 'week', 'month'];
  return (
    <div className={cn('inline-flex rounded-lg bg-muted p-0.5', className)} role="group" aria-label="View">
      {order
        .filter((v) => CALENDAR_VIEWS.includes(v))
        .map((v) => (
          <Button
            key={v}
            variant="ghost"
            size="sm"
            aria-pressed={view === v}
            onClick={() => onChange(v)}
            className={cn(
              'h-8 px-3 active:translate-y-0',
              view === v
                ? 'bg-background text-foreground shadow-raised hover:bg-background'
                : 'text-muted-foreground hover:bg-transparent hover:text-foreground'
            )}
          >
            {VIEW_LABELS[v]}
          </Button>
        ))}
    </div>
  );
}

/** The wait for a calendar, after 300 ms: a thin line under the toolbar, where the grid keeps its place. */
function LoadingLine() {
  const shown = useDelayedFlag(true);
  return (
    <div role="status" aria-label="Loading the calendar" className="relative h-0.5 shrink-0 overflow-hidden bg-transparent">
      {shown && <div className="absolute inset-y-0 left-0 w-1/3 animate-pulse bg-primary" aria-hidden="true" />}
      <span className="sr-only">Loading the calendar</span>
    </div>
  );
}

/** "Tomorrow: New Year holiday", over a phone's day, as on the board. */
function HolidayHint({ marks, day }: { marks: DayMark[]; day: Date }) {
  const holiday = marksOn(marks, addDays(day, 1)).find((mark) => mark.kind === 'holiday');
  if (!holiday) return null;
  return (
    <div className="shrink-0 px-4 pt-2">
      <span className="inline-flex max-w-full items-center truncate rounded-md bg-[var(--calendar-leave-subtle)] px-2 py-0.5 text-caption font-semibold text-[var(--calendar-leave-subtle-foreground)]">
        Tomorrow: {holiday.name ? `${holiday.name} holiday` : 'a holiday'}
      </span>
    </div>
  );
}

/** Whether a thing on the grid is on a day: starts, ends or runs through it. */
function itemOnDay(item: CalendarItem, day: Date): boolean {
  const start = new Date(day.getFullYear(), day.getMonth(), day.getDate()).getTime();
  const end = start + 24 * 60 * 60 * 1000;
  return new Date(item.startsAt).getTime() < end && new Date(item.endsAt).getTime() > start;
}

function DayStrip({ anchor, now, items, onPick }: { anchor: Date; now: Date; items: CalendarItem[]; onPick: (day: Date) => void }) {
  const week = visibleDays(anchor, 'week');
  return (
    <div className="grid grid-cols-7" role="group" aria-label="Days of this week">
      {week.map((day) => {
        const chosen = isSameDay(day, anchor);
        const today = isSameDay(day, now);
        // A dot under a day with something on, as on the board.
        const busy = items.some((item) => itemOnDay(item, day));
        return (
          <Button
            key={dayLabelKey(day)}
            variant="ghost"
            aria-pressed={chosen}
            aria-label={`${format(day, 'EEEE, MMMM d')}${busy ? ', something on' : ''}`}
            onClick={() => onPick(day)}
            className="h-auto flex-col gap-0.5 rounded-lg px-0 py-1 hover:bg-accent/60"
          >
            <span className="text-caption font-normal text-muted-foreground">{format(day, 'EEEEE')}</span>
            <span
              className={cn(
                'flex size-[34px] items-center justify-center rounded-full text-body font-semibold tabular-nums',
                chosen ? 'bg-primary text-primary-foreground' : today ? 'text-primary' : 'text-foreground'
              )}
            >
              {format(day, 'd')}
            </span>
            <span className={cn('size-[5px] rounded-full', busy && !chosen ? 'bg-muted-foreground/60' : 'bg-transparent')} aria-hidden="true" />
          </Button>
        );
      })}
    </div>
  );
}
