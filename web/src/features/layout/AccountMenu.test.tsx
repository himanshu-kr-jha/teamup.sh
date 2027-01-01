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

const entries = (menu: HTMLElement) =>
  Array.from(menu.querySelectorAll<HTMLElement>('[role="menuitem"], [role="menuitemradio"]')).map((el) => el.textContent!.replace(/\s+/g, ' ').trim());

beforeEach(() => {
  state.mayAdminister = false;
  state.approver = false;
  state.pending = 0;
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

  it('holds availability, the theme, What’s new, the shortcuts, Settings, Leave and signing out, in that order', async () => {
    await render();
    const menu = await open();
    expect(entries(menu)).toEqual([
      'Set your availability',
      'Light',
      'Dark',
      'Same as this device',
      expect.stringMatching(/^Focus view/),
      'What’s new',
      expect.stringMatching(/^Keyboard shortcuts/),
      'Settings',
      'Leave',
      'Service status',
      'Sign out',
    ]);
  });

  it('adds Organization only for somebody who runs something there', async () => {
    state.mayAdminister = true;
    await render();
    expect(entries(await open())).toContain('Organization');
  });

  it('adds Leave requests, with how many wait, only for an approver', async () => {
    state.approver = true;
    state.pending = 3;
    await render();
    const menu = await open();
    expect(entries(menu)).toContainEqual(expect.stringMatching(/^Leave requests ?3$/));
    expect(menu.querySelector('[aria-label="3 waiting"]')).not.toBeNull();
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
