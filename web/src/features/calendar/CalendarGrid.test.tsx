// @vitest-environment happy-dom
import { act } from 'react';
import { createRoot, type Root } from 'react-dom/client';
import { afterEach, describe, expect, it, vi } from 'vitest';
import { CalendarGrid } from './CalendarGrid';
import type { CalendarItem } from './layout';

// The grid as the Calendar and PhoneCalendar boards draw it: a long name wraps
// in a tall block, a day has roomy blocks with the whole time, a phone's hours
// are short ("9 AM", "10", "11", "12 PM") with a gutter on the right, and the
// meeting on now has Join on its block.

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;

let root: Root | null = null;
let host: HTMLDivElement | null = null;

const day = new Date(2026, 11, 31);
const at = (h: number, m = 0) => new Date(2026, 11, 31, h, m).toISOString();
const meeting = (title: string, from: [number, number], to: [number, number], extra: Partial<CalendarItem> = {}): CalendarItem =>
  ({ source: 'meeting', kind: 'busy', title, startsAt: at(...from), endsAt: at(...to), id: title, callId: `c-${title}`, status: 'scheduled', ...extra }) as CalendarItem;

function render(props: Partial<Parameters<typeof CalendarGrid>[0]> & { items: CalendarItem[] }) {
  host = document.createElement('div');
  document.body.appendChild(host);
  root = createRoot(host);
  act(() =>
    root!.render(<CalendarGrid days={[day]} now={new Date(2026, 11, 31, 11, 20)} view="day" onSelect={() => {}} {...props} />)
  );
}

const block = (name: string) => Array.from(host!.querySelectorAll('button')).find((b) => b.getAttribute('aria-label')?.startsWith(name))!;
const hourLabels = () => Array.from(host!.querySelectorAll('[aria-hidden="true"] > span')).map((s) => s.textContent);

afterEach(() => {
  act(() => root?.unmount());
  host?.remove();
});

describe('the grid, as on the boards', () => {
  it('lets a long name wrap in a block of an hour or more', () => {
    render({ items: [meeting('Release 2.14 check', [11, 0], [12, 0])], view: 'week' });
    const name = block('Release 2.14 check').querySelector('[data-testid="event-name"]')!;
    expect(name.className).toContain('line-clamp-2');
    expect(name.className).not.toContain('truncate');
  });

  it('gives a day its roomy blocks with the whole time, even for half an hour', () => {
    render({ items: [meeting('Daily scrum', [10, 0], [10, 30])] });
    const b = block('Daily scrum');
    expect(b.textContent).toContain('10:00 – 10:30');
    expect(b.className).toContain('rounded-[10px]');
    expect(b.className).toContain('text-small');
  });

  it('shortens a phone’s hours to the number, with AM or PM on the first and at noon', () => {
    render({ items: [], compact: true });
    const labels = hourLabels();
    expect(labels).toContain('12 PM');
    expect(labels).toContain('10');
    expect(labels).not.toContain('10 AM');
    // The first hour in sight when it opens (an hour before now, 11:20) says which half of the day.
    expect(labels).toContain('8 AM');
  });

  it('keeps a gutter on the right of a phone’s day, as the board does', () => {
    render({ items: [], compact: true });
    expect(host!.querySelector('[data-testid="hours-grid"]')!.className).toContain('pr-3');
  });

  it('puts Join on the block of the meeting on now, when it can be joined from the grid', () => {
    const onJoin = vi.fn();
    const live = meeting('Release 2.14 check', [11, 0], [12, 0]);
    render({ items: [live, meeting('Design review', [14, 0], [15, 0])], onJoin });
    const join = Array.from(host!.querySelectorAll('button')).find((b) => b.getAttribute('aria-label') === 'Join Release 2.14 check')!;
    expect(join).toBeDefined();
    // Beside the block, not inside it: a button in a button is not allowed.
    expect(join.closest('button')).toBe(join);
    expect(Array.from(host!.querySelectorAll('button')).some((b) => b.getAttribute('aria-label') === 'Join Design review')).toBe(false);
    act(() => join.click());
    expect(onJoin).toHaveBeenCalledWith(live);
  });

  it('has no Join on the week’s narrow blocks', () => {
    render({ items: [meeting('Release 2.14 check', [11, 0], [12, 0])], view: 'week', onJoin: () => {} });
    expect(Array.from(host!.querySelectorAll('button')).some((b) => b.getAttribute('aria-label')?.startsWith('Join'))).toBe(false);
  });

  it('names a holiday under the day’s number in the week, as the board’s “New Year”, not in the all-day row', () => {
    render({ items: [], view: 'week', days: [day, new Date(2027, 0, 1)], marks: [{ kind: 'holiday', from: '2027-01-01', name: 'New Year' }] });
    const header = host!.querySelector('[data-testid="week-header"]')!;
    const chip = header.querySelector('[data-testid="day-mark"]')!;
    expect(chip.textContent).toBe('Holiday: New Year');
    expect(chip.querySelector('.sr-only')!.textContent).toBe('Holiday: ');
    expect(chip.className).toContain('--calendar-leave-subtle');
    expect(host!.querySelector('[data-testid="due-row"]')).toBeNull();
  });

  it('gives two meetings side by side in a day their time and room for a long name', () => {
    render({ items: [meeting('Release 2.14 check', [11, 0], [12, 0]), meeting('Platform sync', [11, 30], [12, 30])] });
    const b = block('Release 2.14 check');
    expect(b.textContent).toContain('11:00 – 12:00');
    expect(b.querySelector('[data-testid="event-name"]')!.className).toContain('line-clamp-2');
  });
});
