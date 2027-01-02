// @vitest-environment happy-dom
import { act } from 'react';
import { createRoot, type Root } from 'react-dom/client';
import { MemoryRouter, Route, Routes, useLocation } from 'react-router-dom';
import { QueryClient, QueryClientProvider } from '@tanstack/react-query';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';

// The Activity page of round one's new look (ticket 06): a page of its own in
// place of the bell's dropdown, with All, Mentions, Approvals and Feeds, from
// the notifications the bell already had.

const api = vi.hoisted(() => ({
  list: vi.fn(),
  unreadCount: vi.fn(),
  markRead: vi.fn(),
  markAllRead: vi.fn(),
  archive: vi.fn(),
}));
const leave = vi.hoisted(() => ({ requests: vi.fn(), approve: vi.fn(), reject: vi.fn() }));
const screen = vi.hoisted(() => ({ wide: true }));
const openChat = vi.hoisted(() => vi.fn());
const perm = vi.hoisted(() => ({ value: 'granted' as string, request: vi.fn() }));
const toast = vi.hoisted(() => ({ error: vi.fn(), success: vi.fn() }));
const saved = vi.hoisted(() => ({ list: vi.fn(), save: vi.fn(), remind: vi.fn(), remove: vi.fn() }));

vi.mock('@/shared/api/client', () => ({ notificationsApi: api, leaveApi: leave, savedApi: saved }));
vi.mock('@/features/layout/useIsWide', () => ({ useIsWide: () => screen.wide }));
vi.mock('@/features/search/useOpenChat', () => ({ useOpenChat: () => openChat }));
vi.mock('@/shared/hooks/useDesktopNotifications', () => ({
  useDesktopNotifications: () => ({ permission: perm.value, request: perm.request }),
}));
vi.mock('@teamup/ui/use-toast', () => ({ useToast: () => toast }));

import { ActivityPage } from './ActivityPage';

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;

const now = new Date();
const today = (h: number, m = 0) => new Date(now.getFullYear(), now.getMonth(), now.getDate(), h, m).toISOString();

const MENTION = { id: 'n1', type: 'chat.mention', title: 'You were mentioned in platform', body: 'Ran them. One flaky reconnect.', data: { channelId: 'c1', messageId: 'm1' }, readAt: null, createdAt: today(0, 20) };
const TASK = { id: 'n2', type: 'task.assigned', title: 'PHO-212 assigned to you', body: 'Reconnect loops', data: { taskId: 't1' }, readAt: null, createdAt: today(0, 10) };
const LEAVE = { id: 'n3', type: 'leave.asked', title: 'Pat Lee asked for leave', body: 'Jan 5 - Jan 7, Casual', data: { leaveId: 'l1', userId: 'u9' }, readAt: null, createdAt: today(0, 5) };
const REQUEST = {
  id: 'l1',
  userId: 'u9',
  userName: 'Pat Lee',
  startsOn: '2027-01-05',
  endsOn: '2027-01-07',
  part: 'full',
  note: 'Family function.',
  typeId: 'ty1',
  typeName: 'Casual',
  status: 'pending',
  days: 3,
  left: 9,
  overBy: 0,
  addedAt: '2027-01-02T09:40:00Z',
};
const FEED = { id: 'n4', type: 'feed.alert', title: '#release: Build failed on main', body: 'web tests, part 3 of 8', data: { channelId: 'c2', messageId: 'm2' }, readAt: '2027-01-01T00:00:00Z', createdAt: today(0, 1) };
const ALL = [MENTION, TASK, LEAVE, FEED];

let root: Root | null = null;
let host: HTMLDivElement | null = null;
let where = '';

function Where() {
  const loc = useLocation();
  where = loc.pathname + loc.search;
  return null;
}

async function flush() {
  for (let i = 0; i < 5; i++) await act(async () => await new Promise((r) => setTimeout(r, 0)));
}

async function render(path = '/activity') {
  const client = new QueryClient({ defaultOptions: { queries: { retry: false } } });
  host = document.createElement('div');
  document.body.appendChild(host);
  root = createRoot(host);
  await act(async () =>
    root!.render(
      <QueryClientProvider client={client}>
        <MemoryRouter initialEntries={[path]}>
          <Routes>
            <Route path="/activity" element={<ActivityPage />} />
            <Route path="*" element={<p>Elsewhere</p>} />
          </Routes>
          <Where />
        </MemoryRouter>
      </QueryClientProvider>
    )
  );
  await flush();
  return host;
}

const tabs = () => Array.from(host!.querySelectorAll<HTMLElement>('[role="tab"]'));
const tab = (name: string) => tabs().find((t) => t.textContent!.startsWith(name))!;
const rows = () => Array.from(host!.querySelectorAll<HTMLElement>('[role="tabpanel"] li button[data-activity-item]'));
const rowTitles = () => rows().map((r) => r.querySelector('[data-activity-title]')!.textContent);
const button = (name: string) => Array.from(host!.querySelectorAll<HTMLButtonElement>('button')).find((b) => (b.getAttribute('aria-label') ?? b.textContent)?.trim() === name);

async function click(el: HTMLElement) {
  await act(async () => {
    el.dispatchEvent(new MouseEvent('mousedown', { bubbles: true, button: 0 }));
    el.click();
  });
  await flush();
}

beforeEach(() => {
  perm.value = 'granted';
  api.list.mockResolvedValue({ data: ALL });
  api.unreadCount.mockResolvedValue({ data: { count: 3 } });
  api.markRead.mockResolvedValue({});
  api.markAllRead.mockResolvedValue({});
  api.archive.mockResolvedValue({});
  leave.requests.mockResolvedValue({ pending: [REQUEST], recent: [] });
  leave.approve.mockResolvedValue({});
  leave.reject.mockResolvedValue({});
  openChat.mockResolvedValue('c9');
  screen.wide = true;
  toast.error.mockReset();
  saved.list.mockResolvedValue([]);
  saved.save.mockImplementation(async (t: { kind: string; itemId: string }) => ({ id: 's-new', ...t, label: 'x', remindAt: null, createdAt: now.toISOString() }));
  saved.remove.mockResolvedValue({});
});

afterEach(() => {
  act(() => root?.unmount());
  host?.remove();
  root = null;
  host = null;
  vi.clearAllMocks();
});

describe('the Activity page', () => {
  it('is headed Activity, with how many are new', async () => {
    await render();
    const h1 = host!.querySelector('h1')!;
    expect(h1.textContent).toContain('Activity');
    expect(host!.textContent).toContain('3 new');
  });

  it('on a phone is headed Activity alone, as drawn, and still marks all read', async () => {
    screen.wide = false;
    await render();
    expect(host!.querySelector('h1')!.textContent).toBe('Activity');
    expect(host!.textContent).not.toContain('3 new');
    expect(button('Mark all read')).toBeDefined();
  });

  it('draws the unread dot in the margin, so the icons line up at the edge, with the title in bold', async () => {
    await render();
    const items = Array.from(host!.querySelectorAll<HTMLElement>('[role="tabpanel"] li'));
    expect(items[0].querySelector('[data-unread-dot]')!.className).toContain('absolute');
    expect(items[3].querySelector('[data-unread-dot]')).toBeNull();
    expect(items[0].querySelector('[data-activity-title]')!.parentElement!.className).toContain('font-bold');
    expect(items[3].querySelector('[data-activity-title]')!.parentElement!.className).not.toContain('font-bold');
  });

  it('separates rows with a line on a computer, and by space alone on a phone, as drawn', async () => {
    await render();
    expect(host!.querySelector('[role="tabpanel"] li')!.className).toContain('border-b');
    act(() => root?.unmount());
    host?.remove();
    screen.wide = false;
    await render();
    expect(host!.querySelector('[role="tabpanel"] li')!.className).not.toContain('border-b');
  });

  it('has the tabs All, Mentions, Approvals and Feeds, All chosen first', async () => {
    await render();
    expect(host!.querySelector('[role="tablist"]')!.getAttribute('aria-label')).toBe('Show');
    expect(tabs().map((t) => t.textContent!.replace(/\d+$/, ''))).toEqual(['All', 'Mentions', 'Approvals', 'Feeds', 'Saved']);
    expect(tab('All').getAttribute('aria-selected')).toBe('true');
  });

  it('asks for more than the bell did, so a long history shows', async () => {
    await render();
    expect(api.list).toHaveBeenCalledWith({ limit: 100 });
  });

  it('lists everything under All, newest first, under Today on a phone', async () => {
    screen.wide = false;
    await render();
    expect(rowTitles()).toEqual([MENTION.title, TASK.title, LEAVE.title, FEED.title]);
    expect(host!.querySelector('h2')!.textContent).toBe('Today');
  });

  it('lists them with no day headings on a computer, as drawn, an older one dated in its time column', async () => {
    api.list.mockResolvedValue({ data: [...ALL, { ...FEED, id: 'n9', title: 'Old news', createdAt: '2026-12-29T10:00:00Z' }] });
    await render();
    expect(rowTitles()).toEqual([MENTION.title, TASK.title, LEAVE.title, FEED.title, 'Old news']);
    expect(host!.querySelector('[role="tabpanel"] h2')).toBeNull();
    const old = rows()[4].querySelector('time')!;
    expect(old.textContent).toMatch(/Dec/);
  });

  it('marks what is unread, in words as well as a dot', async () => {
    await render();
    expect(rows()[0].textContent).toContain('Unread');
    expect(rows()[3].textContent).not.toContain('Unread');
  });

  it('names where each came from, as drawn: a request waiting for you says so', async () => {
    await render();
    expect(rows()[0].textContent).toContain('Chat');
    expect(rows()[2].textContent).toContain('Needs your approval');
    expect(rows()[3].textContent).toContain('Feed');
  });

  it('shows only mentions under Mentions, and keeps the tab in the address', async () => {
    await render();
    await click(tab('Mentions'));
    expect(tab('Mentions').getAttribute('aria-selected')).toBe('true');
    expect(rowTitles()).toEqual([MENTION.title]);
    expect(where).toBe('/activity?tab=mentions');
  });

  it('opens on the tab the address names', async () => {
    await render('/activity?tab=feeds');
    expect(tab('Feeds').getAttribute('aria-selected')).toBe('true');
    expect(rowTitles()).toEqual([FEED.title]);
  });

  it('on a phone brings the chosen tab into view, so Saved opened from a link is not hidden off the edge', async () => {
    screen.wide = false;
    const seen: string[] = [];
    const spy = vi.spyOn(Element.prototype, 'scrollIntoView').mockImplementation(function (this: Element) {
      seen.push(this.textContent ?? '');
    });
    try {
      await render('/activity?tab=saved');
      expect(seen).toContain('Saved');
    } finally {
      spy.mockRestore();
    }
  });

  it('beside Saved on a computer says where saved things open, not approvals', async () => {
    await render('/activity?tab=saved');
    const details = host!.querySelector('section[aria-label="Details"]')!;
    expect(details.textContent).toContain('Saved things open where they are');
    expect(details.textContent).not.toContain('Approvals open here');
  });

  it('counts the approvals waiting on the Approvals tab', async () => {
    await render();
    expect(tab('Approvals').textContent).toBe('Approvals1');
    expect(tab('Approvals').getAttribute('aria-label')).toBe('Approvals, 1 unread');
  });

  it('opens a leave request beside the list, marked read, with Approve, Decline and Message', async () => {
    await render('/activity?tab=approvals');
    expect(rowTitles()).toEqual([LEAVE.title]);
    await click(rows()[0]);
    expect(api.markRead).toHaveBeenCalledWith('n3');
    expect(where).toBe('/activity?tab=approvals&item=n3');
    const pane = host!.querySelector<HTMLElement>('section[aria-label="Details"]')!;
    expect(pane.textContent).toContain('Leave request · needs your approval');
    expect(pane.querySelector('h2')!.textContent).toBe('Pat Lee asked for 3 days off');
    expect(pane.textContent).toContain('Casual leave · 9 days left after this');
    expect(pane.textContent).not.toContain('Overlaps');
    expect(pane.textContent).toContain('Family function.');
    expect(button('Approve')).toBeDefined();
    expect(button('Decline')).toBeDefined();
    expect(button('Message Pat')).toBeDefined();
  });

  it('says what is left of the allowance and who else is away then', async () => {
    leave.requests.mockResolvedValue({
      pending: [{ ...REQUEST, allowance: 12, overlaps: [{ id: 'l2', userId: 'u3', userName: 'Bob Baker', startsOn: '2027-01-06', endsOn: '2027-01-06', part: 'full', typeName: 'Casual', status: 'approved' }] }],
      recent: [],
    });
    await render('/activity?tab=approvals&item=n3');
    const pane = host!.querySelector<HTMLElement>('section[aria-label="Details"]')!;
    expect(pane.textContent).toContain('Casual leave · 9 of 12 left after this');
    expect(pane.textContent).toContain('Overlaps');
    expect(pane.textContent).toContain('Bob Baker is away');
  });

  it('approves in place', async () => {
    await render('/activity?tab=approvals&item=n3');
    await click(button('Approve')!);
    expect(leave.approve).toHaveBeenCalledWith('l1', '');
    expect(toast.success).toHaveBeenCalled();
  });

  it('declines in place', async () => {
    await render('/activity?tab=approvals&item=n3');
    await click(button('Decline')!);
    expect(leave.reject).toHaveBeenCalledWith('l1', '');
  });

  it('opens a chat with whoever asked', async () => {
    await render('/activity?item=n3');
    await click(button('Message Pat')!);
    expect(openChat).toHaveBeenCalledWith('u9');
    expect(where).toBe('/chat/c9');
  });

  it('says what was decided on a request no longer waiting, with nothing to press', async () => {
    leave.requests.mockResolvedValue({ pending: [], recent: [{ ...REQUEST, status: 'approved' }] });
    await render('/activity?item=n3');
    const pane = host!.querySelector<HTMLElement>('section[aria-label="Details"]')!;
    expect(pane.textContent).toContain('Leave request · approved');
    expect(button('Approve')).toBeUndefined();
  });

  it('on a phone opens an approval on the leave requests page, as before', async () => {
    screen.wide = false;
    await render('/activity');
    await click(rows()[2]);
    expect(api.markRead).toHaveBeenCalledWith('n3');
    expect(where).toBe('/leave/requests');
  });

  it('on a phone marks one done with a swipe to the left, and says so under the list', async () => {
    screen.wide = false;
    await render();
    const row = rows()[1].closest('li')!;
    await act(async () => {
      row.dispatchEvent(new PointerEvent('pointerdown', { bubbles: true, clientX: 300, clientY: 100, pointerType: 'touch' }));
      row.dispatchEvent(new PointerEvent('pointermove', { bubbles: true, clientX: 160, clientY: 104, pointerType: 'touch' }));
      row.dispatchEvent(new PointerEvent('pointerup', { bubbles: true, clientX: 160, clientY: 104, pointerType: 'touch' }));
    });
    await flush();
    expect(api.archive).toHaveBeenCalledWith('n2');
    expect(host!.textContent).toContain('Swipe left to mark done, right to save for later');
  });

  it('on a phone saves what an item is about with a swipe to the right', async () => {
    screen.wide = false;
    await render();
    const row = rows()[1].closest('li')!;
    await act(async () => {
      row.dispatchEvent(new PointerEvent('pointerdown', { bubbles: true, clientX: 60, clientY: 100, pointerType: 'touch' }));
      row.dispatchEvent(new PointerEvent('pointermove', { bubbles: true, clientX: 220, clientY: 104, pointerType: 'touch' }));
      row.dispatchEvent(new PointerEvent('pointerup', { bubbles: true, clientX: 220, clientY: 104, pointerType: 'touch' }));
    });
    await flush();
    expect(saved.save).toHaveBeenCalledWith({ kind: 'task', itemId: 't1', label: TASK.title });
    expect(api.archive).not.toHaveBeenCalled();
    expect(toast.success).toHaveBeenCalledWith('Saved for later. Find it under Saved.');
  });

  it('lists what was saved under Saved, with its reminder, and takes one off', async () => {
    saved.list.mockResolvedValue([
      { id: 's1', kind: 'message', itemId: 'm1', place: 'c1', label: 'Ran them. One flaky reconnect.', where: '# platform', remindAt: null, createdAt: now.toISOString() },
      { id: 's2', kind: 'task', itemId: 't1', label: 'PHO-212 Reconnect loops', where: 'Tasks · Photon', remindAt: today(23, 0), createdAt: now.toISOString() },
    ]);
    await render('/activity?tab=saved');
    const items = Array.from(host!.querySelectorAll<HTMLElement>('[data-saved-item]'));
    expect(items).toHaveLength(2);
    expect(items[0].textContent).toContain('# platform');
    expect(items[1].textContent).toContain('Reminder Today');
    await click(button('Remove from Saved: Ran them. One flaky reconnect.')!);
    expect(saved.remove).toHaveBeenCalledWith('s1');
    await click(items[1].querySelector<HTMLElement>('button:not([aria-label])')!);
    expect(where).toBe('/tasks/t1');
  });

  it('does not take a short or up-and-down swipe for one', async () => {
    screen.wide = false;
    await render();
    const row = rows()[1].closest('li')!;
    await act(async () => {
      row.dispatchEvent(new PointerEvent('pointerdown', { bubbles: true, clientX: 300, clientY: 100, pointerType: 'touch' }));
      row.dispatchEvent(new PointerEvent('pointermove', { bubbles: true, clientX: 270, clientY: 200, pointerType: 'touch' }));
      row.dispatchEvent(new PointerEvent('pointerup', { bubbles: true, clientX: 270, clientY: 200, pointerType: 'touch' }));
    });
    await flush();
    expect(api.archive).not.toHaveBeenCalled();
  });

  it('on a phone has the tabs All, Mentions, Tasks, Calls and Feeds', async () => {
    screen.wide = false;
    await render();
    expect(tabs().map((t) => t.textContent!.replace(/\d+$/, ''))).toEqual(['All', 'Mentions', 'Tasks', 'Calls', 'Feeds', 'Saved']);
    await click(tab('Tasks'));
    expect(rowTitles()).toEqual([TASK.title]);
  });

  it('opens a task on its page', async () => {
    await render();
    await click(rows()[1]);
    expect(where).toBe('/tasks/t1');
  });

  it('does not mark again what is already read', async () => {
    await render();
    await click(rows()[3]);
    expect(api.markRead).not.toHaveBeenCalled();
    expect(where).toBe('/chat/c2');
  });

  it('marks everything read', async () => {
    await render();
    await click(button('Mark all read')!);
    expect(api.markAllRead).toHaveBeenCalled();
  });

  it('has no Mark all read when nothing is new', async () => {
    api.unreadCount.mockResolvedValue({ data: { count: 0 } });
    await render();
    expect(button('Mark all read')).toBeUndefined();
    expect(host!.textContent).not.toContain('new');
  });

  it('dismisses one, with a button named for it', async () => {
    await render();
    const dismiss = button(`Dismiss: ${TASK.title}`)!;
    expect(dismiss).toBeDefined();
    await click(dismiss);
    expect(api.archive).toHaveBeenCalledWith('n2');
  });

  it('says what went wrong when dismissing fails', async () => {
    api.archive.mockRejectedValue(new Error('boom'));
    await render();
    await click(button(`Dismiss: ${TASK.title}`)!);
    expect(toast.error).toHaveBeenCalled();
  });
});

describe('when there is nothing', () => {
  it('says what would be here under All', async () => {
    api.list.mockResolvedValue({ data: [] });
    api.unreadCount.mockResolvedValue({ data: { count: 0 } });
    await render();
    expect(host!.textContent).toContain('Nothing here yet');
    expect(host!.textContent).toMatch(/mention/i);
  });

  it('says it for each tab in its own words', async () => {
    api.list.mockResolvedValue({ data: [TASK] });
    await render('/activity?tab=approvals');
    expect(host!.textContent).toContain('Nothing to approve');
    await click(tab('Mentions'));
    expect(host!.textContent).toContain('No mentions');
    await click(tab('Feeds'));
    expect(host!.textContent).toContain('No feed alerts');
  });
});

describe('a long history', () => {
  it('says when it shows only the latest 100', async () => {
    const many = Array.from({ length: 100 }, (_, i) => ({ ...FEED, id: `f${i}`, title: `Alert ${i}` }));
    api.list.mockResolvedValue({ data: many });
    await render();
    expect(rows()).toHaveLength(100);
    expect(host!.textContent).toContain('Showing the latest 100');
  });

  it('says nothing about a limit below it', async () => {
    await render();
    expect(host!.textContent).not.toContain('Showing the latest');
  });
});

describe('when it cannot load', () => {
  it('says so, how to fix it, and tries again on Retry', async () => {
    api.list.mockRejectedValueOnce(new Error('offline'));
    await render();
    expect(host!.textContent).toContain('Could not load your activity');
    api.list.mockResolvedValue({ data: ALL });
    await click(button('Retry')!);
    expect(rowTitles()).toHaveLength(4);
  });
});

describe('while it loads', () => {
  it('shows rows in the shape of the list, named for a screen reader', async () => {
    api.list.mockReturnValue(new Promise(() => undefined));
    await render();
    const status = host!.querySelector('[role="status"][aria-busy="true"]')!;
    expect(status.getAttribute('aria-label')).toBe('Loading activity');
  });
});

describe('desktop notifications', () => {
  it('offers to turn them on while the browser has not been asked', async () => {
    perm.value = 'default';
    perm.request.mockResolvedValue('granted');
    await render();
    const turnOn = button('Turn on')!;
    expect(host!.textContent).toContain('Turn on desktop notifications');
    await click(turnOn);
    expect(perm.request).toHaveBeenCalled();
  });

  it('says they are blocked, and where to allow them, quietly under the list rather than above it', async () => {
    perm.value = 'denied';
    await render();
    const note = Array.from(host!.querySelectorAll('p')).find((p) => p.textContent!.includes('Desktop notifications are blocked'))!;
    expect(note).toBeDefined();
    const last = rows()[rows().length - 1];
    // After the last row: on a phone a note nobody can act on here should not push the list down on every visit.
    expect(last.compareDocumentPosition(note) & Node.DOCUMENT_POSITION_FOLLOWING).toBeTruthy();
  });

  it('says nothing once they are on', async () => {
    await render();
    expect(host!.textContent).not.toContain('desktop notifications');
  });
});
