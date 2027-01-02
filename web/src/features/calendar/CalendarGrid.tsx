import { useEffect, useMemo, useRef, useState, type MouseEvent } from 'react';
import { format, isSameDay } from 'date-fns';
import { NotebookPen, Repeat, Video } from 'lucide-react';
import { Dialog, DialogContent, DialogDescription, DialogHeader, DialogTitle } from '@teamup/ui/dialog';
import { Button } from '@teamup/ui/button';
import { cn, formatTime } from '@/shared/utils/cn';
import {
  meetingMissed,
  meetingStillOn,
  MIN_EVENT_MINUTES,
  dayLabelKey,
  allDayOn,
  itemKey,
  itemLabel,
  durationLabel,
  layoutDay,
  overrunMinutes,
  shortRange,
  goingText,
  weekNowLine,
  segmentsForDay,
  slotFromOffset,
  joinTarget,
  type CalendarItem,
  type CalendarView,
  type OverflowChip,
  type PlacedSegment,
  type Segment,
} from './layout';
import type { DueTask } from '@/shared/api/client';
import { DueChip, tasksDueOn } from './DueTasks';
import { countsAsBusy, inviteStateWord, normalizeInviteState } from '@/features/mail/invites';
import { DayMarkChip } from './DayMarkChip';
import { markLabel, marksOn, type DayMark } from './dayMarks';

/** Pixels per hour, as on the board: half an hour holds a name and its time. */
export const HOUR_HEIGHT = 64;
const HOURS = Array.from({ length: 24 }, (_, hour) => hour);
const pixels = (minutes: number) => (minutes / 60) * HOUR_HEIGHT;
/** A strip of an open slot stays showing beside whatever is inside it. */
const INSET_PERCENT = 12;

const EVENT_STYLE: Record<'busy' | 'focus' | 'entry' | 'google' | 'tentative', string> = {
  // An invitation by mail not yet accepted: outlined and light, because it does not take the time.
  tentative: 'border border-dashed border-primary/60 bg-background text-foreground hover:bg-accent',
  busy: 'bg-primary-subtle text-primary-subtle-foreground hover:bg-primary-subtle hover:brightness-95',
  focus: 'bg-warning-subtle text-warning-subtle-foreground hover:bg-warning-subtle hover:brightness-95',
  google: 'bg-info-subtle text-info-subtle-foreground hover:bg-info-subtle hover:brightness-95',
  // Entries are violet on the board: their own layer, not a meeting.
  entry: 'bg-[var(--calendar-entry-subtle)] text-[var(--calendar-entry-subtle-foreground)] hover:bg-[var(--calendar-entry-subtle)] hover:brightness-95',
};

/**
 * The library's button, made flat for a box on the grid: no 44 px touch ring
 * around it (it would cover the meeting beside it), no sinking when pressed,
 * its words wrapping from the top left.
 */
const GRID_BUTTON =
  'h-auto items-stretch justify-start gap-0 whitespace-normal rounded-[7px] px-2 py-0.5 text-left text-caption font-normal leading-[13px] shadow-none active:translate-y-0 coarse:after:content-none [&_svg]:size-2.5';

function inviteStateOf(item: CalendarItem) {
  return item.source === 'mail' ? normalizeInviteState(item.inviteState) : undefined;
}

function rangeText(item: CalendarItem): string {
  const range = `${formatTime(item.startsAt)} to ${formatTime(item.endsAt)}`;
  const over = overrunMinutes(item);
  return over > 0 ? `${range}, extended ${durationLabel(over)}` : range;
}

/** The part of a block past the meeting's planned end, striped so it reads without colour. */
function Overrun({ segment }: { segment: Segment }) {
  if (segment.overrunFromMinute === undefined) return null;
  const top = pixels(segment.overrunFromMinute - segment.startMinute);
  const tall = pixels(segment.endMinute - segment.overrunFromMinute) >= 16;
  return (
    <span
      aria-hidden="true"
      data-testid="overrun"
      style={{ top }}
      className="pointer-events-none absolute inset-x-0 bottom-0 flex items-end border-t border-dashed border-current bg-[repeating-linear-gradient(135deg,transparent,transparent_4px,hsl(var(--primary)/0.28)_4px,hsl(var(--primary)/0.28)_8px)] px-1 pb-0.5"
    >
      {tall && <span className="truncate text-tiny font-semibold uppercase tracking-wide">Extended</span>}
    </span>
  );
}

/** A week, or a day, of hours in a CSS grid. Times are the browser's. */
export function CalendarGrid({
  days,
  items,
  now,
  view,
  onSelect,
  onEmptyClick,
  emptyClickLabel,
  dueTasks = [],
  marks = [],
  marksOf,
  selected = null,
  compact = false,
  onJoin,
}: {
  /** A phone: short hours ("10", "12 PM") and a gutter on the right, as on its board. */
  compact?: boolean;
  /** Join from the block of the meeting on now, in a day's roomy blocks. */
  onJoin?: (item: CalendarItem) => void;
  /** The thing open in the event box, ringed on the grid. */
  selected?: CalendarItem | null;
  days: Date[];
  items: CalendarItem[];
  /** Work due each day, in a row of its own above the hours: a deadline has no time. */
  dueTasks?: DueTask[];
  /** Leave and holidays, with the work due, in the row for the whole day. */
  marks?: DayMark[];
  /** Whose calendar it is, when it is not yours, for "Ann on leave". */
  marksOf?: string;
  now: Date;
  view: CalendarView;
  onSelect: (item: CalendarItem) => void;
  /** Left out for a calendar that is only to be read, such as a report's. */
  onEmptyClick?: (slot: { start: Date; end: Date }) => void;
  emptyClickLabel?: string;
}) {
  const scrollRef = useRef<HTMLDivElement>(null);
  const [pile, setPile] = useState<Segment[] | null>(null);

  // Start around the working day rather than at midnight, once.
  // The first hour in sight on arriving: a phone says AM or PM on it, as its board does.
  const [firstHour] = useState(() => Math.min(Math.max(now.getHours() - 1, 0), 8));
  useEffect(() => {
    const element = scrollRef.current;
    if (!element) return;
    // A little above the hour, so its label is not cut in half by the top edge.
    element.scrollTop = Math.max(0, pixels(firstHour * 60) - 12);
    // Only on arriving; moving through weeks should keep your place.
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, []);

  const columns = `${compact ? '3.25rem' : '3.5rem'} repeat(${days.length}, minmax(0, 1fr))`;
  const gutter = compact && view === 'day';
  const nowLine = weekNowLine(days, now);
  const dueByDay = useMemo(() => days.map((day) => tasksDueOn(dueTasks, day)), [days, dueTasks]);
  const dayMarks = useMemo(() => days.map((day) => marksOn(marks, day)), [days, marks]);
  // A week names a holiday under the day's number, as the board's "New Year"; the rest go in the all-day row.
  const headerHolidays = view === 'week';
  const marksByDay = useMemo(
    () => dayMarks.map((m) => (headerHolidays ? m.filter((mark) => mark.kind !== 'holiday') : m)),
    [dayMarks, headerHolidays]
  );
  const wholeByDay = useMemo(() => days.map((day) => allDayOn(items, day)), [days, items]);
  const allDay = dueByDay.some((due) => due.length > 0) || marksByDay.some((m) => m.length > 0) || wholeByDay.some((w) => w.length > 0);

  return (
    <div ref={scrollRef} className="min-h-0 flex-1 overflow-y-auto overflow-x-hidden" tabIndex={0} aria-label="Hours of the day">
      {(view === 'week' || allDay) && (
        <div className="sticky top-0 z-20 border-b border-border bg-background">
          {view === 'week' && (
            <div className="grid" style={{ gridTemplateColumns: columns }} data-testid="week-header">
              <div />
              {days.map((day, i) => {
                const today = isSameDay(day, now);
                return (
                  <div key={dayLabelKey(day)} className="border-l border-border/60 px-1.5 py-2 text-center">
                    <div className="text-caption text-muted-foreground">{format(day, 'EEE')}</div>
                    <div
                      className={cn(
                        'mx-auto mt-0.5 flex size-[30px] items-center justify-center rounded-full text-body font-semibold tabular-nums',
                        today && 'bg-primary text-primary-foreground'
                      )}
                      aria-current={today ? 'date' : undefined}
                    >
                      {format(day, 'd')}
                    </div>
                    {dayMarks[i]
                      .filter((mark) => mark.kind === 'holiday')
                      .map((mark) => (
                        <div
                          key={`holiday-${mark.from}`}
                          data-testid="day-mark"
                          title={markLabel(mark)}
                          className="mt-1 truncate rounded bg-[var(--calendar-leave-subtle)] px-1 text-caption font-semibold text-[var(--calendar-leave-subtle-foreground)]"
                        >
                          <span className="sr-only">Holiday: </span>
                          {mark.name ?? 'Holiday'}
                        </div>
                      ))}
                  </div>
                );
              })}
            </div>
          )}
          {allDay && (
            <div
              className={cn('grid', view === 'week' && 'border-t border-border')}
              style={{ gridTemplateColumns: columns }}
              data-testid="due-row"
            >
              <div className="py-1.5 pr-1.5 text-right text-caption text-muted-foreground">All day</div>
              {days.map((day, i) => (
                <ul key={dayLabelKey(day)} className="max-h-24 min-w-0 space-y-0.5 overflow-y-auto border-l border-border p-0.5">
                  {marksByDay[i].map((mark) => (
                    <li key={`${mark.kind}-${mark.from}`}>
                      <DayMarkChip mark={mark} whose={marksOf} compact={view === 'week'} />
                    </li>
                  ))}
                  {dueByDay[i].map((task) => (
                    <li key={task.id}>
                      <DueChip task={task} now={now} compact={view === 'week'} />
                    </li>
                  ))}
                  {wholeByDay[i].map((item, n) => (
                    <li key={itemKey(item, n)}>
                      <AllDayChip item={item} onSelect={onSelect} />
                    </li>
                  ))}
                </ul>
              ))}
            </div>
          )}
        </div>
      )}

      <div
        className={cn('relative grid', gutter && 'pr-3')}
        style={{ gridTemplateColumns: columns, height: HOUR_HEIGHT * 24 }}
        data-testid="hours-grid"
      >
        <div className="relative" aria-hidden="true">
          {HOURS.map((hour) =>
            hour === 0 ? null : (
              <span
                key={hour}
                className="absolute right-2 -translate-y-1/2 text-caption tabular-nums text-muted-foreground"
                style={{ top: hour * HOUR_HEIGHT }}
              >
                {format(new Date(2000, 0, 1, hour), compact && hour !== 12 && hour !== firstHour ? 'h' : 'h a')}
              </span>
            )
          )}
        </div>
        {days.map((day) => (
          <DayColumn
            key={dayLabelKey(day)}
            day={day}
            items={items}
            view={view}
            now={now}
            bare={gutter}
            selected={selected}
            onSelect={onSelect}
            onJoin={onJoin}
            onPile={setPile}
            onEmptyClick={onEmptyClick}
            emptyClickLabel={emptyClickLabel}
          />
        ))}
        {/* The board runs the now line across the whole week, over every day's column. */}
        {nowLine !== null && (
          <div
            className="pointer-events-none absolute right-0 z-10 h-0.5 bg-destructive"
            style={{ top: pixels(nowLine) - 1, left: compact ? '3.25rem' : '3.5rem', right: gutter ? '0.75rem' : 0 }}
            aria-label={`Now, ${formatTime(now)}`}
            role="img"
            data-testid="now-line"
          />
        )}
      </div>

      <Dialog open={!!pile} onOpenChange={(open) => !open && setPile(null)}>
        <DialogContent className="max-w-sm">
          <DialogHeader>
            <DialogTitle>Also at this time</DialogTitle>
            <DialogDescription>These overlap too much to fit side by side.</DialogDescription>
          </DialogHeader>
          <ul className="space-y-1">
            {pile?.map((segment) => (
              <li key={itemKey(segment.item, segment.index)}>
                <Button
                  variant="outline"
                  // Named as on the grid, so a meeting reads the same folded or not.
                  aria-label={`${eventName(segment.item)}, ${rangeText(segment.item)}`}
                  className="h-auto w-full flex-col items-stretch gap-0 whitespace-normal px-3 py-2 text-left text-small shadow-none"
                  onClick={() => {
                    setPile(null);
                    onSelect(segment.item);
                  }}
                >
                  <span className="flex min-w-0 items-center gap-1 font-medium">
                    <span className="min-w-0 break-anywhere">{itemLabel(segment.item)}</span>
                    {segment.item.seriesId && <Repeat className="h-3 w-3 shrink-0 text-muted-foreground" aria-hidden="true" />}
                  </span>
                  <span className="block text-caption font-normal tabular-nums text-muted-foreground">{rangeText(segment.item)}</span>
                </Button>
              </li>
            ))}
          </ul>
        </DialogContent>
      </Dialog>
    </div>
  );
}

function DayColumn({
  day,
  items,
  view,
  now,
  bare = false,
  selected,
  onSelect,
  onJoin,
  onPile,
  onEmptyClick,
  emptyClickLabel,
}: {
  day: Date;
  items: CalendarItem[];
  view: CalendarView;
  now: Date;
  /** A phone's day: no line down its left edge, as on its board. */
  bare?: boolean;
  selected?: CalendarItem | null;
  onSelect: (item: CalendarItem) => void;
  onJoin?: (item: CalendarItem) => void;
  onPile: (segments: Segment[]) => void;
  onEmptyClick?: (slot: { start: Date; end: Date }) => void;
  emptyClickLabel?: string;
}) {
  // A wide day has room for more side by side than a seventh of a screen. Beyond
  // this a name is down to its first letters, so the rest go in a chip.
  const maxColumns = view === 'day' ? 3 : 2;
  const layout = useMemo(() => layoutDay(segmentsForDay(items, day), { maxColumns }), [items, day, maxColumns]);

  const clicked = (event: MouseEvent<HTMLDivElement>) => {
    const box = event.currentTarget.getBoundingClientRect();
    const minute = ((event.clientY - box.top) / HOUR_HEIGHT) * 60;
    onEmptyClick?.(slotFromOffset(day, minute));
  };

  return (
    <div className={cn('relative', !bare && 'border-l border-border/60')} role="group" aria-label={format(day, 'EEEE, MMMM d')}>
      {/* The hour lines are the thing you click. Events sit on top of them. */}
      <div
        className={cn('absolute inset-0', onEmptyClick && 'cursor-pointer')}
        title={onEmptyClick ? emptyClickLabel : undefined}
        onClick={onEmptyClick ? clicked : undefined}
      >
        {HOURS.map((hour) => (
          <div
            key={hour}
            className={cn('absolute inset-x-0 border-t border-border/60', hour === 0 && 'border-t-0')}
            style={{ top: hour * HOUR_HEIGHT }}
          />
        ))}
      </div>

      {layout.background.map((segment) => (
        <OpenSlot key={itemKey(segment.item, segment.index)} segment={segment} onSelect={onSelect} />
      ))}

      {layout.events.map((segment) => (
        <EventBlock
          key={itemKey(segment.item, segment.index)}
          segment={segment}
          onSelect={onSelect}
          roomy={view === 'day'}
          chosen={!!selected && sameItem(selected, segment.item)}
        />
      ))}

      {/* The board's Join on the block of the meeting on now: beside the block, since a button cannot hold one. */}
      {view === 'day' &&
        onJoin &&
        layout.events.map((segment) =>
          segment.columns === 1 &&
          segment.endMinute - segment.startMinute >= 45 &&
          new Date(segment.item.startsAt).getTime() <= now.getTime() &&
          joinTarget(segment.item, now) ? (
            <Button
              key={`join-${itemKey(segment.item, segment.index)}`}
              size="sm"
              aria-label={`Join ${itemLabel(segment.item)}`}
              onClick={() => onJoin(segment.item)}
              style={{ top: pixels(segment.endMinute) - 2 - 6 - 30 }}
              className="absolute right-2.5 z-[2] h-[30px] gap-1.5 rounded-lg px-3 font-semibold coarse:after:content-none"
            >
              <Video aria-hidden="true" />
              Join
            </Button>
          ) : null
        )}

      {layout.overflow.map((chip) => (
        <Overflow key={`${chip.startMinute}-${chip.column}`} chip={chip} onPile={onPile} />
      ))}

    </div>
  );
}

function positionStyle(startMinute: number, endMinute: number) {
  return {
    top: pixels(startMinute),
    height: Math.max(pixels(endMinute - startMinute), pixels(MIN_EVENT_MINUTES)) - 2,
  };
}

function OpenSlot({ segment, onSelect }: { segment: Segment; onSelect: (item: CalendarItem) => void }) {
  const { item } = segment;
  return (
    <Button
      variant="ghost"
      onClick={() => onSelect(item)}
      aria-label={`${itemLabel(item)}, ${rangeText(item)}`}
      style={positionStyle(segment.startMinute, segment.endMinute)}
      className={cn(
        GRID_BUTTON,
        'absolute inset-x-0.5 flex-col overflow-hidden border border-dashed border-success/70 bg-[repeating-linear-gradient(45deg,transparent,transparent_6px,hsl(var(--success)/0.12)_6px,hsl(var(--success)/0.12)_12px)] text-success-subtle-foreground hover:bg-success-subtle hover:text-success-subtle-foreground'
      )}
    >
      <span className="block w-full truncate font-medium">{itemLabel(item)}</span>
    </Button>
  );
}

/** "Design sync, repeats", for a reader that cannot see the little arrows. */
function eventName(item: CalendarItem): string {
  return item.seriesId ? `${itemLabel(item)}, repeats` : itemLabel(item);
}

/** The same meeting, whichever copy of it (a live end makes a new object each half minute). */
function sameItem(a: CalendarItem, b: CalendarItem): boolean {
  return a.id && b.id ? a.id === b.id && a.startsAt === b.startsAt : a.startsAt === b.startsAt && a.endsAt === b.endsAt && a.title === b.title;
}

function EventBlock({
  segment,
  onSelect,
  chosen = false,
  roomy = false,
}: {
  segment: PlacedSegment;
  onSelect: (item: CalendarItem) => void;
  /** A day's blocks, as on the phone board: rounder, bigger words, the whole time. */
  roomy?: boolean;
  /** Open in the event box: ringed, as on the board. */
  chosen?: boolean;
}) {
  const { item, column, columns, inset } = segment;
  const area = 100 - (inset ? INSET_PERCENT : 0);
  const width = area / columns;
  const left = (inset ? INSET_PERCENT : 0) + column * width;
  const length = segment.endMinute - segment.startMinute;
  // A second line fits from half an hour; a shorter block says the state beside the name.
  const stateLine = length >= 40;
  // The time when there is room for it: the start on half an hour, the range from 45 minutes.
  // A day is wide enough for two side by side to keep their time and a second line of name.
  const roomFor = columns === 1 || (roomy && columns === 2);
  const showTime = length >= 30 && roomFor && !(inviteStateOf(item) && !stateLine);
  const finished =
    (item.status === 'ended' &&
      !(item.source === 'meeting' && meetingStillOn({ status: item.status, scheduledEnd: item.endsAt }, new Date()))) ||
    (item.source === 'meeting' && meetingMissed({ status: item.status, scheduledEnd: item.endsAt }, new Date()));
  const inviteState = item.source === 'mail' ? normalizeInviteState(item.inviteState) : undefined;
  const kind =
    item.kind === 'focus' || item.kind === 'entry'
      ? item.kind
      : item.source === 'google'
        ? 'google'
        : item.source === 'mail' && !countsAsBusy(inviteState)
          ? 'tentative'
          : 'busy';

  return (
    <Button
      variant="ghost"
      onClick={() => onSelect(item)}
      aria-label={`${eventName(item)}${inviteState ? `, ${inviteStateWord(inviteState)}` : ''}, ${rangeText(item)}`}
      data-invite-state={inviteState}
      style={{ ...positionStyle(segment.startMinute, segment.endMinute), left: `calc(${left}% + 1px)`, width: `calc(${width}% - 4px)` }}
      className={cn(
        GRID_BUTTON,
        'absolute z-[1] flex-col overflow-hidden focus-visible:ring-offset-0',
        EVENT_STYLE[kind],
        roomy && cn('rounded-[10px] px-2.5 text-small leading-[14px]', length >= 45 ? 'py-1.5' : 'py-px'),
        chosen && 'ring-2 ring-primary ring-offset-0',
        finished && !chosen && 'opacity-70',
        (inviteState === 'declined' || item.rsvp === 'no') && 'opacity-60'
      )}
    >
      <Overrun segment={segment} />
      <span className="relative flex w-full min-w-0 items-center gap-0.5 font-medium">
        {kind === 'entry' && <NotebookPen className="shrink-0 opacity-70" aria-hidden="true" />}
        <span
          data-testid="event-name"
          // A block of an hour or more has room for a long name on two lines, as on the board.
          className={cn(
            'min-w-[4ch] font-semibold',
            length >= 60 && roomFor ? 'line-clamp-2 break-words' : 'truncate',
            inviteState === 'declined' && 'line-through'
          )}
        >
          {itemLabel(item)}
        </span>
        {item.seriesId && <Repeat className="shrink-0 opacity-70" aria-hidden="true" data-testid="event-repeats-mark" />}
        {inviteState && !stateLine && (
          <span className="min-w-0 truncate font-normal opacity-80" data-testid="invite-mark">
            · {inviteStateWord(inviteState)}
          </span>
        )}
      </span>
      {inviteState && stateLine && (
        <span className="relative block w-full truncate opacity-80" data-testid="invite-mark">
          {inviteStateWord(inviteState)}
        </span>
      )}
      {showTime && (
        <span className="relative block w-full truncate tabular-nums">
          {length >= 45 || roomy ? shortRange(item.startsAt, item.endsAt) : format(new Date(item.startsAt), 'h:mm')}
          {overrunMinutes(item) > 0 ? `, extended ${durationLabel(overrunMinutes(item))}` : ''}
          {length >= 45 && goingText(item.going) ? ` · ${goingText(item.going)}` : ''}
        </span>
      )}
    </Button>
  );
}

/** An event of whole days, in the all-day row: its name, and an invitation's state. */
function AllDayChip({ item, onSelect }: { item: CalendarItem; onSelect: (item: CalendarItem) => void }) {
  const inviteState = item.source === 'mail' ? normalizeInviteState(item.inviteState) : undefined;
  const tentative = item.source === 'mail' && !countsAsBusy(inviteState);
  return (
    <Button
      variant="ghost"
      onClick={() => onSelect(item)}
      aria-label={`${eventName(item)}${inviteState ? `, ${inviteStateWord(inviteState)}` : ''}, all day`}
      data-invite-state={inviteState}
      data-testid="all-day-event"
      className={cn(
        GRID_BUTTON,
        'flex w-full min-w-0 items-center gap-1 py-0.5 focus-visible:ring-offset-0',
        tentative ? EVENT_STYLE.tentative : EVENT_STYLE.busy,
        inviteState === 'declined' && 'opacity-60'
      )}
    >
      <span className={cn('min-w-[4ch] truncate font-medium', inviteState === 'declined' && 'line-through')}>{itemLabel(item)}</span>
      {inviteState && <span className="min-w-0 truncate opacity-80">· {inviteStateWord(inviteState)}</span>}
    </Button>
  );
}

function Overflow({ chip, onPile }: { chip: OverflowChip; onPile: (segments: Segment[]) => void }) {
  const width = 100 / chip.columns;
  const label = `${chip.segments.length} more at this time`;
  return (
    <Button
      variant="ghost"
      onClick={() => onPile(chip.segments)}
      aria-label={label}
      title={label}
      style={{
        ...positionStyle(chip.startMinute, chip.endMinute),
        left: `calc(${chip.column * width}% + 1px)`,
        width: `calc(${width}% - 2px)`,
      }}
      className={cn(GRID_BUTTON, 'absolute z-[1] items-start justify-center overflow-hidden border border-border bg-muted px-0.5 font-medium hover:bg-accent focus-visible:ring-offset-0')}
    >
      +{chip.segments.length}
    </Button>
  );
}

