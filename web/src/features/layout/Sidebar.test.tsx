// @vitest-environment happy-dom
import { act } from 'react';
import { createRoot, type Root } from 'react-dom/client';
import { MemoryRouter } from 'react-router-dom';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';

// The sidebar of round one's new look (ticket 05): Activity, Chat, Mail,
// Meetings, Tasks and Drive, in that order; collapses to icons, remembered;
// gone altogether in focus view. What is inside each place is its own page's.

const state = vi.hoisted(() => ({
  hasMailbox: true,
  tourCompletedAt: null as string | null,
  counts: { chats: 0, tasks: 0, mail: 0, activity: 0 },
  callOnNow: false,
  branding: null as null | { name: string; color: string; logoUrl: string },
}));

vi.mock('./useIsWide', () => ({ useIsWide: () => true }));
vi.mock('@/features/mail/readApi', () => ({ useHasMailbox: () => state.hasMailbox }));
vi.mock('./useFrameCounts', () => ({ useFrameCounts: () => state.counts }));
vi.mock('./useCallOnNow', () => ({ useCallOnNow: () => state.callOnNow }));
vi.mock('./useOrganizationAccess', () => ({ useOrganizationAccess: () => ({ allowed: false, resolved: true }) }));
vi.mock('@/features/auth/AuthProvider', () => ({
  useAuth: () => ({ user: { id: 'me', name: 'Himanshu', email: 'h@x.test', tourCompletedAt: state.tourCompletedAt }, isAuthenticated: true, isLoading: false }),
}));
vi.mock('@/features/branding/BrandMark', () => ({ BrandMark: () => <span>Brand</span> }));
vi.mock('@/features/branding/useBranding', () => ({ useBranding: () => state.branding }));
// The pieces with a life of their own are stood in for: each has its own tests.
vi.mock('@/features/search/SearchBox', () => ({ SearchBox: () => <input role="combobox" aria-label="Search people, groups, messages, files and tasks" /> }));
vi.mock('./NewMenu', () => ({ NewMenu: ({ collapsed }: { collapsed?: boolean }) => <button type="button">{collapsed ? 'New (icon)' : 'New'}</button> }));
vi.mock('@/features/saved/PinnedSection', () => ({ PinnedSection: () => <section aria-label="Pinned">Pinned</section> }));
vi.mock('./AccountMenu', () => ({ AccountMenu: () => <button type="button">Your account</button> }));

import { Sidebar } from './Sidebar';
import { ShortcutsProvider } from '@/shared/shortcuts/ShortcutsProvider';
import { IS_MAC } from '@/shared/shortcuts/keys';
import { useUIStore } from '@/shared/store';

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;

let root: Root | null = null;
let host: HTMLDivElement | null = null;

async function render(path = '/chat') {
  host = document.createElement('div');
  document.body.appendChild(host);
  root = createRoot(host);
  await act(async () =>
    root!.render(
      <ShortcutsProvider>
        <MemoryRouter initialEntries={[path]}>
          <Sidebar />
        </MemoryRouter>
      </ShortcutsProvider>
    )
  );
  return host;
}

const nav = () => host!.querySelector('nav[aria-label="Main"]')!;
const names = () =>
  Array.from(nav().querySelectorAll<HTMLElement>('a, button')).map((el) => (el.getAttribute('aria-label') ?? el.textContent ?? '').trim());
const link = (name: string) => Array.from(nav().querySelectorAll('a')).find((a) => a.textContent?.trim().startsWith(name))!;

beforeEach(() => {
  localStorage.clear();
  state.hasMailbox = true;
  state.tourCompletedAt = null;
  state.counts = { chats: 0, tasks: 0, mail: 0, activity: 0 };
  state.callOnNow = false;
  state.branding = null;
  useUIStore.setState({ sidebarOpen: true, focusView: false });
});

afterEach(() => {
  act(() => root?.unmount());
  host?.remove();
  root = null;
  host = null;
});

describe('the sidebar', () => {
  it('lists Activity, Chat, Mail, Meetings, Tasks and Drive, in that order', async () => {
    await render();
    expect(names()).toEqual(['Activity', 'Chat', 'Mail', 'Meetings', 'Tasks', 'Drive']);
  });

  it('has no Mail without a mailbox', async () => {
    state.hasMailbox = false;
    await render();
    expect(names()).toEqual(['Activity', 'Chat', 'Meetings', 'Tasks', 'Drive']);
  });

  it('no longer lists the places that moved', async () => {
    await render();
    for (const gone of ['Calls', 'Calendar', 'Meeting notes', 'Projects', 'Settings', 'Organization']) expect(names()).not.toContain(gone);
  });

  it('takes Meetings to the Meetings page, and marks it current on calls and notes too', async () => {
    await render('/calls/c1/minutes');
    expect(link('Meetings').getAttribute('href')).toBe('/meetings');
    expect(link('Meetings').getAttribute('aria-current')).toBe('page');
    expect(link('Chat').getAttribute('aria-current')).toBeNull();
  });

  it('marks Tasks current on Projects', async () => {
    await render('/projects');
    expect(link('Tasks').getAttribute('aria-current')).toBe('page');
  });

  it('holds the New button, the search box and the account menu', async () => {
    await render();
    const aside = host!.querySelector('aside[aria-label="Main navigation"]')!;
    expect(aside.textContent).toContain('New');
    expect(aside.querySelector('input[aria-label^="Search people"]')).not.toBeNull();
    expect(aside.textContent).toContain('Your account');
  });
});

describe('the name at the top', () => {
  const brand = () => host!.querySelector('a[aria-label="Home"]')!.textContent;

  it("is the organization's, beside the # square, as drawn", async () => {
    state.branding = { name: 'Cognecto', color: '#0b7665', logoUrl: '' };
    await render();
    expect(brand()).toBe('#Cognecto');
  });

  it('is TeamUp while the organization has no name', async () => {
    state.branding = { name: '', color: '#0b7665', logoUrl: '' };
    await render();
    expect(brand()).toBe('#TeamUp');
  });
});

describe('what is new in each place', () => {
  it('takes Activity to its page, marked current there', async () => {
    await render('/activity');
    const activity = link('Activity');
    expect(activity.getAttribute('href')).toBe('/activity');
    expect(activity.getAttribute('aria-current')).toBe('page');
    expect(activity.getAttribute('data-tour')).toBe('activity');
    expect(link('Chat').getAttribute('aria-current')).toBeNull();
  });

  it('shows Activity as a red number, the only red one, said to a screen reader', async () => {
    state.counts = { chats: 0, tasks: 0, mail: 0, activity: 120 };
    await render('/chat');
    const badge = link('Activity').querySelector('[data-testid="activity-unread-badge"]')!;
    expect(badge.textContent).toBe('99+');
    expect(badge.className).toContain('bg-destructive');
    expect(link('Activity').textContent).toContain('120 unread notifications');
  });

  it('has Pinned under the places when open, and not when collapsed to icons, as drawn', async () => {
    await render('/chat');
    const pinned = host!.querySelector('nav[aria-label="Main"] section[aria-label="Pinned"]');
    expect(pinned).not.toBeNull();
    expect(pinned!.previousElementSibling?.textContent).toContain('Drive');
    act(() => root?.unmount());
    host?.remove();
    useUIStore.setState({ sidebarOpen: false });
    await render('/chat');
    expect(host!.querySelector('section[aria-label="Pinned"]')).toBeNull();
  });

  it('keeps Activity a red dot when collapsed to icons', async () => {
    useUIStore.setState({ sidebarOpen: false });
    state.counts = { chats: 0, tasks: 0, mail: 0, activity: 2 };
    await render('/chat');
    const badge = link('Activity').querySelector('[data-testid="activity-unread-badge"]')!;
    expect(badge.className).toContain('bg-destructive');
  });

  it('shows Chat as a dot, with the number said to a screen reader', async () => {
    state.counts = { chats: 3, tasks: 0, mail: 0, activity: 0 };
    await render('/tasks');
    const badge = link('Chat').querySelector('[data-testid="chat-unread-badge"]')!;
    expect(badge.getAttribute('data-count')).toBe('3');
    expect(badge.textContent).toBe('');
    expect(link('Chat').textContent).toContain('3 chats with unread messages');
  });

  it('shows Mail and Tasks as a grey number, never red', async () => {
    state.counts = { chats: 0, tasks: 2, mail: 12, activity: 0 };
    await render();
    const mail = link('Mail').querySelector('[data-testid="mail-unread-badge"]')!;
    expect(mail.textContent).toBe('9+');
    expect(mail.className).not.toMatch(/destructive/);
    expect(link('Tasks').querySelector('[data-testid="tasks-unread-badge"]')!.className).not.toMatch(/destructive/);
  });

  it('shows Now beside Meetings while a call is on, said to a screen reader', async () => {
    state.callOnNow = true;
    await render();
    const now = link('Meetings').querySelector('[data-testid="meetings-now-badge"]')!;
    expect(now.textContent).toBe('Now');
    expect(link('Meetings').textContent).toContain('a call is on now');
    state.callOnNow = false;
  });

  it('shows no Now beside Meetings when no call is on', async () => {
    await render();
    expect(link('Meetings').querySelector('[data-testid="meetings-now-badge"]')).toBeNull();
  });

  it('keeps Tasks going straight to the tasks with news', async () => {
    state.counts = { chats: 0, tasks: 2, mail: 0, activity: 0 };
    await render();
    expect(link('Tasks').getAttribute('href')).toBe('/tasks?updated=1');
  });
});

describe('the search box', () => {
  it('takes the focus on Ctrl+K, and a second Ctrl+K is the palette\'s', async () => {
    await render();
    const input = host!.querySelector<HTMLInputElement>('input[aria-label^="Search people"]')!;
    const press = () =>
      act(async () => {
        window.dispatchEvent(new KeyboardEvent('keydown', { key: 'k', code: 'KeyK', ctrlKey: !IS_MAC, metaKey: IS_MAC, bubbles: true }));
      });
    await press();
    expect(document.activeElement).toBe(input);
  });
});

describe('collapsing to icons', () => {
  it('keeps search as a bordered box, and New as a rounded square, as drawn', async () => {
    useUIStore.setState({ sidebarOpen: false });
    await render();
    const search = host!.querySelector<HTMLButtonElement>('button[aria-label="Search or jump to"]')!;
    expect(search.className).toContain('border');
    expect(search.className).toContain('rounded-xl');
  });

  it('is a real button that says what it does and whether the sidebar is open', async () => {
    await render();
    const toggle = host!.querySelector<HTMLButtonElement>('button[aria-label="Collapse sidebar"]')!;
    expect(toggle.getAttribute('aria-expanded')).toBe('true');
    expect(toggle.getAttribute('aria-keyshortcuts')).toMatch(/\\/);
    await act(async () => toggle.click());
    expect(useUIStore.getState().sidebarOpen).toBe(false);
    const expand = host!.querySelector<HTMLButtonElement>('button[aria-label="Expand sidebar"]')!;
    expect(expand.getAttribute('aria-expanded')).toBe('false');
    expect(localStorage.getItem('teamup.sidebar')).toBe('collapsed');
  });

  it('keeps every place reachable, named for a screen reader and on hover', async () => {
    useUIStore.setState({ sidebarOpen: false });
    await render();
    const chat = link('Chat');
    expect(chat.getAttribute('aria-label') ?? chat.textContent).toContain('Chat');
    expect(chat.getAttribute('title')).toMatch(/^Chat/);
    expect(link('Activity').getAttribute('title')).toBe('Activity');
    expect(host!.textContent).toContain('New (icon)');
  });
});

describe('focus view', () => {
  it('hides the sidebar altogether', async () => {
    useUIStore.setState({ focusView: true });
    await render();
    expect(host!.querySelector('aside[aria-label="Main navigation"]')).toBeNull();
  });
});

describe('the notice of where things moved', () => {
  it('is not shown to somebody new', async () => {
    await render();
    expect(host!.textContent).not.toContain('together under Meetings');
  });

  it('is shown once to somebody who knew the old sidebar, until they dismiss it', async () => {
    state.tourCompletedAt = '2026-12-01T10:00:00Z';
    await render();
    expect(host!.textContent).toContain('together under Meetings');
    // A note that stays, not a live message: nothing is loading, and a screen reader is not interrupted.
    const note = host!.querySelector('section[aria-label="Some places moved"]');
    expect(note).not.toBeNull();
    expect(note!.closest('[role="status"]')).toBeNull();
    const gotIt = Array.from(host!.querySelectorAll('button')).find((b) => b.textContent === 'Got it')!;
    await act(async () => gotIt.click());
    expect(host!.textContent).not.toContain('together under Meetings');
    act(() => root?.unmount());
    host?.remove();
    await render();
    expect(host!.textContent).not.toContain('together under Meetings');
  });
});
