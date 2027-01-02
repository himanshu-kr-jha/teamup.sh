// @vitest-environment happy-dom
import { act } from 'react';
import { createRoot, type Root } from 'react-dom/client';
import { MemoryRouter } from 'react-router-dom';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';

// The bar across the top of a phone in round one's new look. On a computer
// everything it held is in the sidebar, so it is not there at all.

const state = vi.hoisted(() => ({ hasMailbox: true, counts: { chats: 0, tasks: 0, mail: 0, activity: 0 } }));

vi.mock('./useIsWide', () => ({ useIsWide: () => false }));
vi.mock('@/features/mail/readApi', () => ({ useHasMailbox: () => state.hasMailbox }));
vi.mock('@/features/branding/BrandMark', () => ({ BrandMark: () => <span>Brand</span> }));
vi.mock('@/features/search/SearchBox', () => ({ SearchBox: ({ variant }: { variant?: string }) => <input data-variant={variant ?? 'bar'} aria-label="Search" /> }));
vi.mock('./useFrameCounts', () => ({ useFrameCounts: () => state.counts }));

import { Header } from './Header';

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;

let root: Root | null = null;
let host: HTMLDivElement | null = null;

async function render() {
  host = document.createElement('div');
  document.body.appendChild(host);
  root = createRoot(host);
  await act(async () =>
    root!.render(
      <MemoryRouter>
        <Header />
      </MemoryRouter>
    )
  );
  return host.querySelector('header')!;
}

beforeEach(() => {
  state.hasMailbox = true;
  state.counts = { chats: 0, tasks: 0, mail: 0, activity: 0 };
});

afterEach(() => {
  act(() => root?.unmount());
  host?.remove();
});

describe('the bar across the top', () => {
  it('is for phones only: the sidebar carries all of it on a computer', async () => {
    expect((await render()).className).toMatch(/(^|\s)lg:hidden(\s|$)/);
  });

  it('has the search box and, with Mail in the tabs, Activity as a bell', async () => {
    const header = await render();
    expect(header.querySelector('input[data-variant="bar"]')).not.toBeNull();
    const bell = header.querySelector<HTMLAnchorElement>('a[href="/activity"]')!;
    expect(bell.getAttribute('aria-label')).toBe('Activity');
  });

  it('puts Activity’s red number on the bell, said to a screen reader', async () => {
    state.counts = { chats: 0, tasks: 0, mail: 0, activity: 2 };
    const header = await render();
    const bell = header.querySelector<HTMLAnchorElement>('a[href="/activity"]')!;
    expect(bell.getAttribute('aria-label')).toBe('Activity, 2 unread notifications');
    expect(bell.querySelector('[data-testid="activity-unread-badge"]')?.textContent).toBe('2');
  });

  it('has no bell when Activity has a tab of its own', async () => {
    state.hasMailbox = false;
    const header = await render();
    expect(header.querySelector('a[href="/activity"]')).toBeNull();
  });

  it('no longer holds the theme, availability or account menu, which moved to More', async () => {
    const header = await render();
    for (const gone of ['Switch to dark mode', 'Switch to light mode', 'Set your availability', 'User menu']) {
      expect(header.querySelector(`[aria-label="${gone}"]`)).toBeNull();
    }
  });
});
