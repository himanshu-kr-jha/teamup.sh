import { useCallback, useEffect, useMemo, useRef, useState, type KeyboardEvent } from 'react';
import { addDays, addMonths, format, isSameDay, isSameMonth, startOfMonth } from 'date-fns';
import { ChevronLeft, ChevronRight } from 'lucide-react';
import { Button, IconButton } from '@teamup/ui/button';
import './calendar.css';
import { cn } from '@/shared/utils/cn';
import { CALENDAR_LAYERS, dayLabelKey, visibleDays, type CalendarLayer } from './layout';

/**
 * The left column of the calendar board: the small month to jump to a day, and
 * the layers to show or hide. Each layer has its own colour, the one it has on
 * the grid (entries violet and leave pink are only the calendar's, so they are
 * here rather than in the library's tokens).
 */

export const LAYER_DOT: Record<CalendarLayer, string> = {
  meetings: 'bg-primary',
  focus: 'bg-warning',
  entries: 'bg-[var(--calendar-entry)]',
  google: 'bg-info',
  tasks: 'bg-success',
  leave: 'bg-[var(--calendar-leave)]',
};

const HIDDEN_KEY = 'calendar.hiddenLayers';

function readHidden(): CalendarLayer[] {
  try {
    const raw = JSON.parse(localStorage.getItem(HIDDEN_KEY) ?? '[]');
    return Array.isArray(raw) ? raw.filter((l): l is CalendarLayer => CALENDAR_LAYERS.some((c) => c.id === l)) : [];
  } catch {
    return [];
  }
}

/** Which layers are hidden, kept in this browser so the calendar opens as it was left. */
export function useHiddenLayers(): [Set<CalendarLayer>, (layer: CalendarLayer, shown: boolean) => void] {
  const [hidden, setHidden] = useState<CalendarLayer[]>(readHidden);
  useEffect(() => {
    try {
      localStorage.setItem(HIDDEN_KEY, JSON.stringify(hidden));
    } catch {
      /* private mode */
    }
  }, [hidden]);
  const set = useCallback(
    (layer: CalendarLayer, shown: boolean) =>
      setHidden((now) => (shown ? now.filter((l) => l !== layer) : now.includes(layer) ? now : [...now, layer])),
    []
  );
  return [useMemo(() => new Set(hidden), [hidden]), set];
}

/** The six layers, each a checkbox with its colour. */
export function LayerList({ hidden, onChange }: { hidden: Set<CalendarLayer>; onChange: (layer: CalendarLayer, shown: boolean) => void }) {
  return (
    <ul className="space-y-0.5">
      {CALENDAR_LAYERS.map((layer) => (
        <li key={layer.id}>
          <label className="flex h-8 cursor-pointer items-center gap-2.5 rounded-md text-small text-foreground">
            <input
              type="checkbox"
              className="size-4 shrink-0 cursor-pointer rounded accent-primary"
              checked={!hidden.has(layer.id)}
              onChange={(e) => onChange(layer.id, e.target.checked)}
            />
            <span className={cn('size-2.5 shrink-0 rounded-[3px]', LAYER_DOT[layer.id])} aria-hidden="true" />
            {layer.label}
          </label>
        </li>
      ))}
    </ul>
  );
}

const WEEKDAYS = ['M', 'T', 'W', 'T', 'F', 'S', 'S'];

/** How far each arrow moves the focused day. */
const STEP: Record<string, number> = { ArrowLeft: -1, ArrowRight: 1, ArrowUp: -7, ArrowDown: 7 };

/**
 * The small month: the days on screen tinted, today filled. Its own arrows move
 * only it; picking a day moves the calendar there. For a keyboard it is a grid
 * of weeks with one stop in the tab order, the arrow keys moving between days.
 */
export function MiniMonth({ anchor, shown, now, onPick }: { anchor: Date; shown: Date[]; now: Date; onPick: (day: Date) => void }) {
  const [month, setMonth] = useState(() => startOfMonth(anchor));
  // The day that holds the tab stop, and is focused when the arrows move it.
  const [cursor, setCursor] = useState(anchor);
  const [moved, setMoved] = useState(false);
  const gridRef = useRef<HTMLDivElement>(null);
  // Moving the calendar to another month brings the small one with it.
  useEffect(() => {
    setMonth(startOfMonth(anchor));
    setCursor(anchor);
  }, [anchor]);
  const days = useMemo(() => {
    const all = visibleDays(month, 'month');
    // Five rows when the month fits in five, as on the board.
    return all.length > 35 && !isSameMonth(all[35], month) ? all.slice(0, 35) : all;
  }, [month]);
  const weeks = useMemo(() => Array.from({ length: days.length / 7 }, (_, i) => days.slice(i * 7, i * 7 + 7)), [days]);
  const onScreen = useMemo(() => new Set(shown.map(dayLabelKey)), [shown]);
  const title = format(month, 'MMMM yyyy');
  // The stop is on the cursor when it is in this month, else on the month's first day.
  const stop = isSameMonth(cursor, month) ? dayLabelKey(cursor) : dayLabelKey(month);

  // After an arrow, the focus follows the cursor, onto the next page if need be.
  useEffect(() => {
    if (!moved) return;
    gridRef.current?.querySelector<HTMLButtonElement>(`[data-day="${dayLabelKey(cursor)}"]`)?.focus();
    setMoved(false);
  }, [moved, cursor, month]);

  const onKey = (event: KeyboardEvent<HTMLButtonElement>, day: Date) => {
    const step = STEP[event.key];
    if (!step) return;
    event.preventDefault();
    const next = addDays(day, step);
    if (!isSameMonth(next, month)) setMonth(startOfMonth(next));
    setCursor(next);
    setMoved(true);
  };

  return (
    <div>
      <div className="mb-1.5 flex items-center">
        <p className="flex-1 text-small font-semibold text-foreground">{title}</p>
        <IconButton label="Previous month" size="sm" className="size-7" onClick={() => setMonth((m) => addMonths(m, -1))}>
          <ChevronLeft aria-hidden="true" />
        </IconButton>
        <IconButton label="Next month" size="sm" className="size-7" onClick={() => setMonth((m) => addMonths(m, 1))}>
          <ChevronRight aria-hidden="true" />
        </IconButton>
      </div>
      <div ref={gridRef} role="grid" aria-label={title} className="grid grid-cols-7 gap-y-1 text-center text-caption tabular-nums">
        <div role="row" className="contents">
          {WEEKDAYS.map((w, i) => (
            <span key={i} role="columnheader" className="pb-0.5 text-caption font-semibold text-muted-foreground">
              {w}
            </span>
          ))}
        </div>
        {weeks.map((week) => (
          <div key={dayLabelKey(week[0])} role="row" className="contents">
            {week.map((day) => {
              const key = dayLabelKey(day);
              const today = isSameDay(day, now);
              const inRange = onScreen.has(key);
              const other = !isSameMonth(day, month);
              return (
                <span key={key} role="gridcell" aria-selected={inRange} className="flex justify-center">
                  <Button
                    variant="ghost"
                    data-day={key}
                    tabIndex={key === stop ? 0 : -1}
                    aria-label={format(day, 'EEEE, MMMM d')}
                    aria-current={today ? 'date' : undefined}
                    onClick={() => {
                      setCursor(day);
                      onPick(day);
                    }}
                    onKeyDown={(event) => onKey(event, day)}
                    className={cn(
                      'h-6 w-8 rounded-full px-0 text-caption font-normal tabular-nums shadow-none active:translate-y-0 coarse:after:content-none',
                      today
                        ? 'bg-primary font-bold text-primary-foreground'
                        : inRange
                          ? cn('bg-primary-subtle hover:bg-primary/15', other ? 'text-muted-foreground' : 'text-primary-subtle-foreground')
                          : other
                            ? 'text-muted-foreground/70 hover:bg-accent'
                            : 'text-foreground hover:bg-accent'
                    )}
                  >
                    {format(day, 'd')}
                  </Button>
                </span>
              );
            })}
          </div>
        ))}
      </div>
    </div>
  );
}
