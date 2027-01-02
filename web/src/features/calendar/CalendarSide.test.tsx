// @vitest-environment happy-dom
import { act } from 'react';
import { createRoot, type Root } from 'react-dom/client';
import { afterEach, describe, expect, it, vi } from 'vitest';
import { MiniMonth } from './CalendarSide';

// The small month of the calendar's left column, for a keyboard: a grid of
// weeks (one row each), one stop in the tab order, and the arrows moving
// between days as in any date picker.

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;

let root: Root | null = null;
let host: HTMLDivElement | null = null;

const anchor = new Date(2026, 11, 31);

function render(onPick = vi.fn()) {
  host = document.createElement('div');
  document.body.appendChild(host);
  root = createRoot(host);
  act(() => root!.render(<MiniMonth anchor={anchor} shown={[anchor]} now={anchor} onPick={onPick} />));
  return onPick;
}

const days = () => Array.from(host!.querySelectorAll<HTMLButtonElement>('[role="gridcell"] button'));
const named = (label: string) => days().find((b) => b.getAttribute('aria-label') === label)!;

afterEach(() => {
  act(() => root?.unmount());
  host?.remove();
});

describe('the small month', () => {
  it('has a row for each week, under a row of weekday names', () => {
    render();
    const rows = Array.from(host!.querySelectorAll('[role="row"]'));
    // December 2026 starts on a Tuesday: five weeks, and the names.
    expect(rows).toHaveLength(6);
    expect(rows.slice(1).every((row) => row.querySelectorAll('[role="gridcell"]').length === 7)).toBe(true);
  });

  it('is one stop in the tab order, on the day the calendar shows', () => {
    render();
    const stops = days().filter((b) => b.tabIndex === 0);
    expect(stops).toHaveLength(1);
    expect(stops[0].getAttribute('aria-label')).toBe('Thursday, December 31');
  });

  it('moves between days with the arrows, and Enter picks one', () => {
    const onPick = render();
    const start = named('Thursday, December 31');
    act(() => start.focus());
    act(() => {
      start.dispatchEvent(new KeyboardEvent('keydown', { key: 'ArrowUp', bubbles: true }));
    });
    const up = named('Thursday, December 24');
    expect(document.activeElement).toBe(up);
    expect(up.tabIndex).toBe(0);
    act(() => {
      up.dispatchEvent(new KeyboardEvent('keydown', { key: 'ArrowLeft', bubbles: true }));
    });
    expect(document.activeElement).toBe(named('Wednesday, December 23'));
    act(() => (document.activeElement as HTMLButtonElement).click());
    expect(onPick).toHaveBeenCalledWith(new Date(2026, 11, 23));
  });

  it('turns the page when the arrows go past the month', () => {
    render();
    const start = named('Thursday, December 31');
    act(() => start.focus());
    act(() => {
      start.dispatchEvent(new KeyboardEvent('keydown', { key: 'ArrowRight', bubbles: true }));
    });
    expect(host!.textContent).toContain('January 2027');
    expect(document.activeElement?.getAttribute('aria-label')).toBe('Friday, January 1');
  });
});
