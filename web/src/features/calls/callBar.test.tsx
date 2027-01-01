// @vitest-environment happy-dom
import { act } from 'react';
import { createRoot, type Root } from 'react-dom/client';
import { afterEach, describe, expect, it, vi } from 'vitest';
import { CallBar, LeaveCallButton, PhoneMoreControls } from './CallBar';
import { HandBadge, HandsContext } from './Hands';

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

  it('says "Hand 1st" on a big tile, and only the number on a small one', () => {
    const big = render(
      <HandsContext.Provider value={hands as never}>
        <HandBadge identity="alice" small={false} />
      </HandsContext.Provider>
    );
    const badge = big.querySelector('[data-testid="hand-badge"]') as HTMLElement;
    expect(badge.textContent).toBe('Hand 1st');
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
