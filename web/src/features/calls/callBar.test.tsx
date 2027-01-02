// @vitest-environment happy-dom
import { act } from 'react';
import { createRoot, type Root } from 'react-dom/client';
import { afterEach, describe, expect, it, vi } from 'vitest';
import { CallBar, GuestLeaveView, LeaveCallButton, PhoneMoreControls } from './CallBar';
import { HandBadge, HandsContext, HandsInBar, HandsStrip } from './Hands';

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;

// Round one, ticket 09 (ROUND1.md section 5): one control bar under the call,
// with Leave at its right end; on a phone the buttons that do not fit one row
// are under More, in a sheet from the bottom; a raised hand on a tile says its
// place in the queue in words.

let root: Root | null = null;

function render(node: React.ReactNode) {
  const host = document.createElement('div');
  document.body.appendChild(host);
  root = createRoot(host);
  act(() => root!.render(node));
  return host;
}

afterEach(() => {
  act(() => root?.unmount());
  root = null;
  document.body.innerHTML = '';
});

describe('the call control bar', () => {
  it('is one labelled group with the controls in the middle and Leave apart from them', () => {
    const leave = vi.fn();
    const host = render(
      <CallBar status={<span>5 people</span>} leave={<LeaveCallButton onLeave={leave} />}>
        <button type="button">Turn your microphone off</button>
      </CallBar>
    );
    const bar = host.querySelector('[role="group"]') as HTMLElement;
    expect(bar.getAttribute('aria-label')).toBe('Call controls');
    const buttons = [...bar.querySelectorAll('button')].map((b) => b.getAttribute('aria-label') ?? b.textContent);
    // Leave is last, so Tab reaches it after everything else.
    expect(buttons).toEqual(['Turn your microphone off', 'Leave the call']);
    expect(bar.textContent).toContain('5 people');
  });

  it('leaves the call when Leave is pressed', () => {
    const leave = vi.fn();
    const host = render(<LeaveCallButton onLeave={leave} />);
    const button = host.querySelector('button[aria-label="Leave the call"]') as HTMLButtonElement;
    expect(button.className).toMatch(/\bbg-destructive\b/);
    act(() => button.click());
    expect(leave).toHaveBeenCalledTimes(1);
  });
});

describe('More, on a phone', () => {
  it('opens a sheet from the bottom holding the controls that did not fit', () => {
    const host = render(
      <PhoneMoreControls>
        <button type="button">Background effects</button>
      </PhoneMoreControls>
    );
    expect(document.body.textContent).not.toContain('Background effects');
    const more = host.querySelector('button[aria-label="More call controls"]') as HTMLButtonElement;
    expect(more).not.toBeNull();
    act(() => more.click());
    const sheet = document.querySelector('[role="dialog"]') as HTMLElement;
    expect(sheet).not.toBeNull();
    expect(sheet.textContent).toContain('More');
    expect(sheet.textContent).toContain('Background effects');
  });

  it('closes once something in it is chosen from a menu, so what that opens is not under it', () => {
    const chosen = vi.fn();
    const host = render(
      <PhoneMoreControls>
        <div role="menuitem" tabIndex={-1} onClick={chosen}>
          Rename the call
        </div>
      </PhoneMoreControls>
    );
    act(() => (host.querySelector('button[aria-label="More call controls"]') as HTMLButtonElement).click());
    const item = document.querySelector('[role="menuitem"]') as HTMLElement;
    act(() => item.click());
    expect(chosen).toHaveBeenCalledTimes(1);
    expect(document.querySelector('[data-testid="call-more-sheet"]')).toBeNull();
  });
});

describe('a raised hand on a tile', () => {
  const hands = {
    queue: [{ identity: 'alice', device: 'alice', name: 'Alice Archer', position: 1, at: 0 }],
    mine: null,
    canRaise: true,
    canLowerOthers: false,
    pending: false,
    toggle: () => undefined,
    lower: () => undefined,
    lowerAll: () => undefined,
  };

  it('says "Hand raised · 1st" on a big tile, and only the number on a small one', () => {
    const big = render(
      <HandsContext.Provider value={hands as never}>
        <HandBadge identity="alice" small={false} />
      </HandsContext.Provider>
    );
    const badge = big.querySelector('[data-testid="hand-badge"]') as HTMLElement;
    expect(badge.textContent).toBe('Hand raised \u00b7 1st');
    expect(badge.getAttribute('aria-label')).toBe('Hand raised, 1st in line');
    expect(badge.className).toMatch(/\bbg-warning-subtle\b/);
    act(() => root?.unmount());
    document.body.innerHTML = '';

    const small = render(
      <HandsContext.Provider value={hands as never}>
        <HandBadge identity="alice" small />
      </HandsContext.Provider>
    );
    expect(small.querySelector('[data-testid="hand-badge"]')?.textContent).toBe('1');
  });
});

/** Pretends the window is narrower than a laptop (below 1024 px) or wider, for useMediaQuery. */
function windowWidth(phone: boolean) {
  vi.stubGlobal('matchMedia', (query: string) => ({
    matches: query.includes('max-width: 1023px') || query.includes('max-width: 639px') ? phone : !phone,
    media: query,
    addEventListener: () => undefined,
    removeEventListener: () => undefined,
  }));
}

describe('where the raised hands go', () => {
  const hands = {
    queue: [{ identity: 'alice', device: 'alice', name: 'Alice Archer', position: 1, at: 0 }],
    mine: null,
    canRaise: true,
    canLowerOthers: false,
    pending: false,
    toggle: () => undefined,
    lower: () => undefined,
    lowerAll: () => undefined,
  };
  const both = (
    <HandsContext.Provider value={hands as never}>
      <HandsStrip />
      <CallBar status={<HandsInBar />}>
        <button type="button">Turn your microphone off</button>
      </CallBar>
    </HandsContext.Provider>
  );

  afterEach(() => vi.unstubAllGlobals());

  it('at the left of the control bar on a laptop, and not above the people', () => {
    windowWidth(false);
    const host = render(both);
    const bar = host.querySelector('[role="group"]') as HTMLElement;
    expect(bar.querySelector('[data-testid="hands-chip"]')?.textContent).toContain('1 hand raised');
    expect(host.querySelector('[data-testid="hands-strip"]')).toBeNull();
    // Amber under the pointer too: the call is dark, where a quiet button turns grey.
    const chip = bar.querySelector('[data-testid="hands-chip"]') as HTMLElement;
    expect(chip.className.split(' ')).not.toContain('dark:hover:bg-accent');
  });

  it('in a row of its own above the people on a phone or tablet, so the bar never moves when a hand goes up', () => {
    windowWidth(true);
    const host = render(both);
    const bar = host.querySelector('[role="group"]') as HTMLElement;
    expect(bar.querySelector('[data-testid="hands-chip"]')).toBeNull();
    expect(host.querySelector('[data-testid="hands-strip"] [data-testid="hands-chip"]')?.textContent).toContain('1 hand raised');
  });

  it('nowhere while no hand is up', () => {
    windowWidth(false);
    const host = render(
      <HandsContext.Provider value={{ ...hands, queue: [] } as never}>
        <HandsStrip />
        <CallBar status={<HandsInBar />}>
          <button type="button">Turn your microphone off</button>
        </CallBar>
      </HandsContext.Provider>
    );
    expect(host.querySelector('[data-testid="hands-chip"]')).toBeNull();
  });
});

describe('a guest in the call', () => {
  it('leaves from the end of the same bar, once, however often Leave is pressed', () => {
    const leave = vi.fn();
    const host = render(
      <CallBar leave={<GuestLeaveView onLeave={leave} />}>
        <button type="button">Turn your microphone off</button>
      </CallBar>
    );
    const bar = host.querySelector('[role="group"]') as HTMLElement;
    const buttons = [...bar.querySelectorAll('button')];
    const last = buttons[buttons.length - 1];
    expect(last.getAttribute('aria-label')).toBe('Leave the call');
    act(() => last.click());
    act(() => last.click());
    expect(leave).toHaveBeenCalledTimes(1);
    expect(last.disabled).toBe(true);
  });
});
