// @vitest-environment happy-dom
import { act } from 'react';
import { createRoot, type Root } from 'react-dom/client';
import { QueryClient, QueryClientProvider } from '@tanstack/react-query';
import { AxiosError, type InternalAxiosRequestConfig } from 'axios';
import { afterEach, describe, expect, it, vi } from 'vitest';
import type { GuestLink } from '@/shared/api/client';
import { useToastStore } from '@/shared/hooks/useToast';

const guestLink = vi.hoisted(() => vi.fn());
const setGuestListHidden = vi.hoisted(() => vi.fn());
vi.mock('@/shared/api/client', () => ({ callsApi: { guestLink, setGuestListHidden } }));

import { GuestAccess } from './GuestAccess';

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;

// Hide guest list (.scratch/mail/spec.md, "Invitations list everyone"): the
// organizer turns it on in the meeting's Guests section; each guest's
// invitation then names only the organizer and that guest, guests already
// invited get a quiet update saying so, and guests see nobody else invited.
// Off, the default, everybody is listed.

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
  useToastStore.setState({ toasts: [] });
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
const toasts = () => useToastStore.getState().toasts.map((t) => t.description);

describe('Hide guest list in the meeting dialog', () => {
  it('is off by default and turns on for the organizer', async () => {
    const el = await render(base);
    const sw = toggle(el);
    expect(sw).not.toBeNull();
    expect(sw!.getAttribute('aria-checked')).toBe('false');
    expect(el.textContent).toContain('Guests see who else is invited, in the invitation, on their calendar and on the guest page.');
    expect(el.textContent).toContain('Turning it on sends the guests already invited an update that names only the organizer and them.');

    setGuestListHidden.mockResolvedValue({ data: { ...base, hideGuestList: true } });
    await act(async () => sw!.click());
    await settle();
    expect(setGuestListHidden).toHaveBeenCalledWith('c1', true);
    expect(toggle(el)!.getAttribute('aria-checked')).toBe('true');
    expect(el.textContent).toContain('Each guest sees only the organizer and themselves, in the invitation, on their calendar and on the guest page.');
    expect(toasts()).toContain('Guest list hidden. Guests already invited get an update that names only the organizer and them.');
  });

  it('turns off again, and says that sends nothing', async () => {
    const el = await render({ ...base, hideGuestList: true });
    setGuestListHidden.mockResolvedValue({ data: base });
    await act(async () => toggle(el)!.click());
    await settle();
    expect(setGuestListHidden).toHaveBeenCalledWith('c1', false);
    expect(toggle(el)!.getAttribute('aria-checked')).toBe('false');
    expect(toasts()).toContain('Guest list shown. Guests see everybody on the guest page now, and in the next email about the meeting.');
  });

  it('is there before the guest links are made, so a list can be hidden before anybody is invited', async () => {
    const el = await render({ ...base, enabled: false, directPath: undefined, path: undefined, passcode: undefined, invites: [] });
    expect(toggle(el)).not.toBeNull();
  });

  it('is only read by somebody who cannot manage the guests, as a note under the heading', async () => {
    const el = await render({ ...base, canManage: false, hideGuestList: true });
    expect(toggle(el)).toBeNull();
    const note = el.querySelector('[data-testid="guest-list-hidden-note"]');
    expect(note?.textContent).toBe('The guest list is hidden from guests.');
    // It belongs to the section, right under its heading, not to the list of guests below.
    const heading = el.querySelector('section[aria-label="Guests"] > p');
    expect(heading?.nextElementSibling).toBe(note);
    await act(async () => root?.unmount());
    root = null;
    const shown = await render({ ...base, canManage: false });
    expect(toggle(shown)).toBeNull();
    expect(shown.querySelector('[data-testid="guest-list-hidden-note"]')).toBeNull();
  });

  it('says what went wrong when the change fails, and stays as it was', async () => {
    const el = await render(base);
    const config = { headers: {} } as InternalAxiosRequestConfig;
    setGuestListHidden.mockRejectedValue(
      new AxiosError('boom', 'ERR_BAD_RESPONSE', config, undefined, { status: 500, statusText: '', data: {}, headers: {}, config })
    );
    await act(async () => toggle(el)!.click());
    await settle();
    expect(toggle(el)!.getAttribute('aria-checked')).toBe('false');
    expect(toasts()).toContain('Could not change who guests see.');
    expect(toggle(el)!.disabled).toBe(false);
  });

  it('cannot be pressed again while the change is on its way', async () => {
    const el = await render(base);
    let finish: (v: { data: GuestLink }) => void = () => {};
    setGuestListHidden.mockReturnValue(new Promise((resolve) => (finish = resolve)));
    await act(async () => toggle(el)!.click());
    expect(toggle(el)!.disabled).toBe(true);
    await act(async () => toggle(el)!.click());
    expect(setGuestListHidden).toHaveBeenCalledTimes(1);
    await act(async () => finish({ data: { ...base, hideGuestList: true } }));
    await settle();
    expect(toggle(el)!.disabled).toBe(false);
    expect(toggle(el)!.getAttribute('aria-checked')).toBe('true');
  });

  it('leaves a passcode being edited open', async () => {
    const el = await render(base);
    const passcodeButton = [...el.querySelectorAll('button')].find((b) => b.textContent === 'Passcode');
    await act(async () => passcodeButton!.click());
    expect(el.querySelector('#passcode-c1')).not.toBeNull();
    setGuestListHidden.mockResolvedValue({ data: { ...base, hideGuestList: true } });
    await act(async () => toggle(el)!.click());
    await settle();
    expect(el.querySelector('#passcode-c1')).not.toBeNull();
  });

  it('says that inviting somebody new does not update the guests already invited', async () => {
    const el = await render(base);
    expect(el.textContent).toContain('Inviting somebody new does not send the guests already invited an update; they see the new guest in the next one.');
  });
});
