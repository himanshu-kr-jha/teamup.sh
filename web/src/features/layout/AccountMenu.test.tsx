// @vitest-environment happy-dom
import { act } from 'react';
import { createRoot, type Root } from 'react-dom/client';
import { MemoryRouter } from 'react-router-dom';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';

// The account menu at the foot of the sidebar (ticket 05): your availability,
// the theme, What's new, the keyboard shortcuts, Settings, Organization for
// administrators, Leave and signing out. It took these over from the top bar.

const state = vi.hoisted(() => ({
  mayAdminister: false,
  approver: false,
  pending: 0,
  leaveLeft: null as number | null,
  fresh: 0,
  logout: vi.fn(),
}));

vi.mock('./useOrganizationAccess', () => ({ useOrganizationAccess: () => ({ allowed: state.mayAdminister, resolved: true }) }));
vi.mock('@/features/auth/AuthProvider', () => ({
  useAuth: () => ({ user: { id: 'me', name: 'Himanshu', email: 'h@x.test' }, logout: state.logout }),
}));
vi.mock('@/features/presence/usePresence', () => ({ usePresence: () => ({ personOf: () => ({ status: 'available' }) }) }));
vi.mock('@/features/presence/AvailabilityPicker', () => ({ AvailabilityPicker: () => <div role="dialog" aria-label="Your availability" /> }));
vi.mock('@/features/leave/LeavePage', () => ({
  useLeaveRequestCount: () => ({ data: { approver: state.approver, pending: state.pending } }),
}));
vi.mock('@/shared/components/UserAvatar', () => ({ UserAvatar: () => null }));
vi.mock('./useAccountNumbers', () => ({ useLeaveLeft: () => state.leaveLeft, useWhatsNewCount: () => state.fresh }));

import { AccountMenu } from './AccountMenu';
import { useUIStore } from '@/shared/store';

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;

let root: Root | null = null;
let host: HTMLDivElement | null = null;

async function render() {
  host = document.createElement('div');
  document.body.appendChild(host);
  root = createRoot(host);
  await act(async () =>
    root!.render(
      <MemoryRouter initialEntries={['/chat']}>
        <AccountMenu />
      </MemoryRouter>
    )
  );
}

async function open() {
  const trigger = host!.querySelector<HTMLButtonElement>('button[aria-label="Your account"]')!;
  await act(async () => {
    trigger.dispatchEvent(new PointerEvent('pointerdown', { bubbles: true, button: 0 }));
  });
  return document.querySelector<HTMLElement>('[role="menu"]')!;
}

/** Each entry's words, with its parts (the name, the value at its end) spaced apart. */
const entries = (menu: HTMLElement) =>
  Array.from(menu.querySelectorAll<HTMLElement>('[role="menuitem"], [role="menuitemradio"]')).map((el) =>
    Array.from(el.childNodes)
      .map((n) => n.textContent ?? '')
      .join(' ')
      .replace(/\s+/g, ' ')
      .trim()
  );

beforeEach(() => {
  state.mayAdminister = false;
  state.approver = false;
  state.pending = 0;
  state.leaveLeft = null;
  state.fresh = 0;
  state.logout.mockReset();
  useUIStore.setState({ focusView: false });
});

afterEach(() => {
  act(() => root?.unmount());
  host?.remove();
  root = null;
  host = null;
});

describe('the account menu', () => {
  it('is a real button named for a screen reader, saying it opens a menu', async () => {
    await render();
    const trigger = host!.querySelector<HTMLButtonElement>('button[aria-label="Your account"]')!;
    expect(trigger).not.toBeNull();
    expect(trigger.getAttribute('aria-haspopup')).toBe('menu');
  });

  it('holds availability, Leave, Settings, the theme, What’s new, the shortcuts and signing out, in the order drawn', async () => {
    await render();
    const menu = await open();
    expect(entries(menu)).toEqual([
      'Set availability Available',
      'Leave',
      'Settings',
      expect.stringMatching(/^Theme (Light|Dark|Same as this device)$/),
      expect.stringMatching(/^Focus view/),
      'What’s new',
      expect.stringMatching(/^Keyboard shortcuts/),
      'Service status',
      'Sign out',
    ]);
  });

  it('says how many days of leave are left, and how many changes are new, beside their entries', async () => {
    state.leaveLeft = 12;
    state.fresh = 2;
    await render();
    const menu = await open();
    expect(entries(menu)).toContain('Leave 12 days left');
    expect(entries(menu)).toContain('What’s new 2');
  });

  it('puts the theme a step further in, with the three choices', async () => {
    await render();
    const menu = await open();
    const theme = Array.from(menu.querySelectorAll<HTMLElement>('[role="menuitem"]')).find((el) => el.textContent!.startsWith('Theme'))!;
    expect(theme.getAttribute('aria-haspopup')).toBe('menu');
  });

  it('adds Organization only for somebody who runs something there', async () => {
    state.mayAdminister = true;
    await render();
    const list = entries(await open());
    expect(list).toContain('Organization');
    expect(list.indexOf('Organization')).toBeLessThan(list.indexOf('Settings'));
  });

  it('adds Leave requests, with how many wait, only for an approver', async () => {
    state.approver = true;
    state.pending = 3;
    await render();
    const menu = await open();
    expect(entries(menu)).toContainEqual(expect.stringMatching(/^Leave requests ?3/));
    // Said in words to a screen reader, which reads no label on a plain span.
    const item = Array.from(menu.querySelectorAll<HTMLElement>('[role="menuitem"]')).find((el) => el.textContent!.startsWith('Leave requests'))!;
    expect(item.querySelector('.sr-only')?.textContent).toBe(', 3 waiting');
    expect(menu.querySelector('[aria-label="3 waiting"]')).toBeNull();
    // A quiet number at the end, like What's new's, as every value in the menu is drawn.
    const number = Array.from(item.querySelectorAll('span[aria-hidden="true"]')).find((el) => el.textContent === '3')!;
    expect(number.className).toContain('text-muted-foreground');
    expect(number.className).not.toContain('bg-primary');
  });

  it('turns focus view on', async () => {
    await render();
    const menu = await open();
    const item = Array.from(menu.querySelectorAll<HTMLElement>('[role="menuitem"]')).find((el) => el.textContent!.startsWith('Focus view'))!;
    await act(async () => item.click());
    expect(useUIStore.getState().focusView).toBe(true);
  });

  it('signs you out', async () => {
    await render();
    const menu = await open();
    const item = Array.from(menu.querySelectorAll<HTMLElement>('[role="menuitem"]')).find((el) => el.textContent === 'Sign out')!;
    await act(async () => item.click());
    expect(state.logout).toHaveBeenCalledTimes(1);
  });
});
