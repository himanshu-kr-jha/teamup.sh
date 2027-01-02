// @vitest-environment happy-dom
import { act } from 'react';
import { createRoot, type Root } from 'react-dom/client';
import { MemoryRouter } from 'react-router-dom';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';

// The tabs along the bottom of a phone in round one's new look (ticket 05):
// Chat, Mail, Meetings, Tasks and More, with Activity the bell in the header;
// without a mailbox Activity keeps a tab. More holds the rest.

const state = vi.hoisted(() => ({
  hasMailbox: true,
  mayAdminister: false,
  counts: { chats: 0, tasks: 0, mail: 0, activity: 0 },
  logout: () => {},
}));

vi.mock('./useIsWide', () => ({ useIsWide: () => false }));
vi.mock('@/features/mail/readApi', () => ({ useHasMailbox: () => state.hasMailbox }));
vi.mock('./useFrameCounts', () => ({ useFrameCounts: () => state.counts }));
vi.mock('./useOrganizationAccess', () => ({ useOrganizationAccess: () => ({ allowed: state.mayAdminister, resolved: true }) }));
vi.mock('@/features/auth/AuthProvider', () => ({
  useAuth: () => ({ user: { id: 'me', name: 'Himanshu', email: 'h@x.test', tourCompletedAt: null }, logout: state.logout }),
}));
vi.mock('@/features/presence/usePresence', () => ({ usePresence: () => ({ personOf: () => ({ status: 'available' }) }) }));
vi.mock('@/features/presence/AvailabilityPicker', () => ({ AvailabilityPicker: () => <div role="dialog" aria-label="Your availability" /> }));
vi.mock('@/features/leave/LeavePage', () => ({ useLeaveRequestCount: () => ({ data: { approver: false, pending: 0 } }) }));
vi.mock('@/shared/components/UserAvatar', () => ({ UserAvatar: () => null }));

import { BottomNav } from './BottomNav';
import { useShortcutPanels } from '@/shared/shortcuts/ShortcutsProvider';

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;

let root: Root | null = null;
let host: HTMLDivElement | null = null;

async function render(path = '/chat') {
  host = document.createElement('div');
  document.body.appendChild(host);
  root = createRoot(host);
  await act(async () =>
    root!.render(
      <MemoryRouter initialEntries={[path]}>
        <BottomNav />
      </MemoryRouter>
    )
  );
}

const bar = () => host!.querySelector('nav[aria-label="Sections"]')!;
const tabNames = () => Array.from(bar().querySelectorAll<HTMLElement>('a, button')).map((el) => el.textContent!.trim());
const tab = (name: string) => Array.from(bar().querySelectorAll<HTMLElement>('a, button')).find((el) => el.textContent!.trim().startsWith(name))!;
const sheet = () => document.querySelector<HTMLElement>('[role="dialog"]');

beforeEach(() => {
  state.hasMailbox = true;
  state.mayAdminister = false;
  state.counts = { chats: 0, tasks: 0, mail: 0, activity: 0 };
});

afterEach(() => {
  act(() => root?.unmount());
  host?.remove();
  root = null;
  host = null;
});

describe('the tabs', () => {
  it('are Chat, Mail, Meetings, Tasks and More for somebody with a mailbox', async () => {
    await render();
    expect(tabNames()).toEqual(['Chat', 'Mail', 'Meetings', 'Tasks', 'More']);
  });

  it('are Activity, Chat, Meetings, Tasks and More without one, Activity being the notifications', async () => {
    state.hasMailbox = false;
    await render();
    expect(tabNames()).toEqual(['Activity', 'Chat', 'Meetings', 'Tasks', 'More']);
    expect(tab('Activity').getAttribute('href')).toBe('/activity');
  });

  it('take Activity to its page, current there, with a red number', async () => {
    state.hasMailbox = false;
    state.counts = { chats: 0, tasks: 0, mail: 0, activity: 3 };
    await render('/activity');
    const activity = bar().querySelector<HTMLAnchorElement>('a[href="/activity"]')!;
    expect(activity.getAttribute('aria-current')).toBe('page');
    const badge = activity.querySelector('[data-testid="activity-unread-badge"]')!;
    expect(badge.textContent).toBe('3');
    expect(badge.className).toContain('bg-destructive');
    expect(activity.textContent).toContain('3 unread notifications');
  });

  it('take Meetings to the Meetings page and mark it current on a call', async () => {
    await render('/calls/room-1');
    expect(tab('Meetings').getAttribute('href')).toBe('/meetings');
    expect(tab('Meetings').getAttribute('aria-current')).toBe('page');
  });

  it('mark More current on a page it holds', async () => {
    await render('/drive');
    expect(tab('More').getAttribute('aria-current')).toBe('page');
  });

  it('show Chat as a dot, with the number kept for the screen reader and the tests', async () => {
    state.counts = { chats: 4, tasks: 0, mail: 0, activity: 0 };
    await render('/tasks');
    const badge = tab('Chat').querySelector('[data-testid="chat-unread-badge"]')!;
    expect(badge.getAttribute('data-count')).toBe('4');
    expect(tab('Chat').textContent).toContain('4 chats with unread messages');
  });
});

describe('More', () => {
  it('opens a sheet with Drive, Projects, Leave, What’s new and Settings', async () => {
    await render();
    await act(async () => tab('More').click());
    const more = sheet()!;
    const links = Array.from(more.querySelectorAll('ul a')).map((a) => [a.textContent!.trim(), a.getAttribute('href')]);
    expect(links).toEqual([
      ['Drive', '/drive'],
      ['Projects', '/projects'],
      ['Leave', '/leave'],
      ['What’s new', '/whats-new'],
      ['Settings', '/settings'],
    ]);
  });

  it('adds Organization for an administrator', async () => {
    state.mayAdminister = true;
    await render();
    await act(async () => tab('More').click());
    expect(Array.from(sheet()!.querySelectorAll('ul a')).map((a) => a.textContent!.trim())).toContain('Organization');
  });

  it('has your availability, the theme and signing out, which the account menu has on a computer', async () => {
    await render();
    await act(async () => tab('More').click());
    const more = sheet()!;
    expect(more.querySelector('button[aria-label="Set your availability"]')).not.toBeNull();
    expect(more.querySelector('[role="radiogroup"][aria-label="Theme"]')).not.toBeNull();
    expect(Array.from(more.querySelectorAll('button')).some((b) => b.textContent === 'Sign out')).toBe(true);
  });

  it('opens the keyboard shortcuts, for a tablet or a phone with a keyboard, and gets out of their way', async () => {
    await render();
    await act(async () => tab('More').click());
    const open = Array.from(sheet()!.querySelectorAll('button')).find((b) => b.textContent?.trim() === 'Keyboard shortcuts');
    expect(open).toBeDefined();
    await act(async () => open!.click());
    expect(useShortcutPanels.getState().help).toBe(true);
    expect(tab('More').getAttribute('aria-expanded')).toBe('false');
    act(() => useShortcutPanels.getState().setHelp(false));
  });

  it('is a real button that says whether its sheet is open', async () => {
    await render();
    expect(tab('More').tagName).toBe('BUTTON');
    expect(tab('More').getAttribute('aria-haspopup')).toBe('dialog');
  });
});
