// @vitest-environment happy-dom
import { act } from 'react';
import { createRoot, type Root } from 'react-dom/client';
import { QueryClient, QueryClientProvider } from '@tanstack/react-query';
import { afterEach, describe, expect, it, vi } from 'vitest';
import type { GuestLink } from '@/shared/api/client';

const guestLink = vi.hoisted(() => vi.fn());
const setGuestListHidden = vi.hoisted(() => vi.fn());
vi.mock('@/shared/api/client', () => ({ callsApi: { guestLink, setGuestListHidden } }));

import { GuestAccess } from './GuestAccess';

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;

// Hide guest list (.scratch/mail/spec.md, "Invitations list everyone"): the
// organizer turns it on in the meeting's Guests section; each guest's
// invitation then names only the organizer and that guest, and guests see
// nobody else invited. Off, the default, everybody is listed.

const base: GuestLink = {
  enabled: true,
  directPath: '/join/direct',
  path: '/join/code',
  passcode: '482913',
  canManage: true,
  invites: [{ email: 'pat@client.test' }],
  mailConfigured: true,
  hideGuestList: false,
};

let root: Root | null = null;

/** Lets the query and the save resolve inside act, so React applies every update before the test looks. */
async function settle() {
  for (let i = 0; i < 5; i++) {
    await act(async () => {
      await new Promise((resolve) => setTimeout(resolve, 0));
    });
  }
}

afterEach(async () => {
  await act(async () => root?.unmount());
  root = null;
  document.body.innerHTML = '';
  vi.clearAllMocks();
});

async function render(link: GuestLink) {
  guestLink.mockResolvedValue({ data: link });
  const el = document.createElement('div');
  document.body.appendChild(el);
  root = createRoot(el);
  const client = new QueryClient({ defaultOptions: { queries: { retry: false } } });
  await act(async () =>
    root!.render(
      <QueryClientProvider client={client}>
        <GuestAccess callId="c1" title="Pitch" />
      </QueryClientProvider>
    )
  );
  await settle();
  expect(el.querySelector('section[aria-label="Guests"]')).not.toBeNull();
  return el;
}

const toggle = (el: HTMLElement) => el.querySelector<HTMLButtonElement>('button[role="switch"][aria-label="Hide guest list"]');

describe('Hide guest list in the meeting dialog', () => {
  it('is off by default and turns on for the organizer', async () => {
    const el = await render(base);
    const sw = toggle(el);
    expect(sw).not.toBeNull();
    expect(sw!.getAttribute('aria-checked')).toBe('false');
    expect(el.textContent).toContain('Every guest sees who else is invited');

    setGuestListHidden.mockResolvedValue({ data: { ...base, hideGuestList: true } });
    await act(async () => sw!.click());
    await settle();
    expect(setGuestListHidden).toHaveBeenCalledWith('c1', true);
    expect(toggle(el)!.getAttribute('aria-checked')).toBe('true');
    expect(el.textContent).toContain('Each guest sees only you and themselves');
  });

  it('turns off again', async () => {
    const el = await render({ ...base, hideGuestList: true });
    setGuestListHidden.mockResolvedValue({ data: base });
    await act(async () => toggle(el)!.click());
    await settle();
    expect(setGuestListHidden).toHaveBeenCalledWith('c1', false);
    expect(toggle(el)!.getAttribute('aria-checked')).toBe('false');
  });

  it('is there before the guest links are made, so a list can be hidden before anybody is invited', async () => {
    const el = await render({ ...base, enabled: false, directPath: undefined, path: undefined, passcode: undefined, invites: [] });
    expect(toggle(el)).not.toBeNull();
  });

  it('is only read by somebody who cannot manage the guests', async () => {
    const el = await render({ ...base, canManage: false, hideGuestList: true });
    expect(toggle(el)).toBeNull();
    expect(el.textContent).toContain('The guest list is hidden from guests.');
    await act(async () => root?.unmount());
    root = null;
    const shown = await render({ ...base, canManage: false });
    expect(toggle(shown)).toBeNull();
    expect(shown.textContent).not.toContain('The guest list is hidden from guests.');
  });
});
