// @vitest-environment happy-dom
import { act } from 'react';
import { createRoot, type Root } from 'react-dom/client';
import { QueryClient, QueryClientProvider } from '@tanstack/react-query';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';

// Take attendance in the stand-up dialog (owner, 2 January 2027): on for a new
// one; off hides what only attendance uses, the join window and the camera rule.

const state = vi.hoisted(() => ({ sent: [] as { kind: string; body: Record<string, unknown> }[] }));

vi.mock('../notetaker', () => ({ TakeNotesSwitch: () => null, useNotesDefault: () => undefined }));
vi.mock('@/shared/components/PeoplePicker', () => ({ PeoplePicker: () => null, TeamPicker: () => null }));
vi.mock('@/shared/api/client', () => ({
  standingApi: {
    audienceOptions: () => Promise.resolve({ data: { everyone: true, teams: [], people: [] } }),
    create: (body: Record<string, unknown>) => {
      state.sent.push({ kind: 'create', body });
      return Promise.resolve({ data: {} });
    },
    update: (_id: string, body: Record<string, unknown>) => {
      state.sent.push({ kind: 'update', body });
      return Promise.resolve({ data: {} });
    },
  },
}));

import { StandingMeetingDialog } from './StandingMeetingDialog';
import type { StandingMeeting } from './standing';

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;

let root: Root | null = null;
let host: HTMLDivElement | null = null;

async function render(meeting: StandingMeeting | null) {
  host = document.createElement('div');
  document.body.appendChild(host);
  root = createRoot(host);
  const client = new QueryClient({ defaultOptions: { queries: { retry: false } } });
  await act(async () =>
    root!.render(
      <QueryClientProvider client={client}>
        <StandingMeetingDialog open meeting={meeting} onOpenChange={() => {}} />
      </QueryClientProvider>
    )
  );
  await act(async () => new Promise((r) => setTimeout(r, 0)));
}

const attendanceSwitch = () => document.body.querySelector<HTMLButtonElement>('#standingAttendance')!;
const camera = () => document.body.querySelector('#standingCamera');
const window = () => document.body.querySelector('[data-testid="attend-window"]');
const submit = () => Array.from(document.body.querySelectorAll<HTMLButtonElement>('button[type="submit"]'))[0];

beforeEach(() => {
  state.sent = [];
});

afterEach(() => {
  act(() => root?.unmount());
  host?.remove();
  root = null;
  host = null;
});

const scrum: StandingMeeting = {
  id: 's1',
  name: 'Coffee',
  timeOfDay: '16:00',
  timeZone: 'UTC',
  weekdays: [1, 2, 3],
  durationMinutes: 15,
  takeAttendance: false,
  audience: { everyone: true, teams: [], people: [] },
};

describe('Take attendance in the stand-up dialog', () => {
  it('is on for a new stand-up, with the join window and the camera rule', async () => {
    await render(null);
    expect(attendanceSwitch().getAttribute('aria-checked')).toBe('true');
    expect(document.body.textContent).toContain('Take attendance');
    expect(camera()).toBeTruthy();
    expect(window()).toBeTruthy();
  });

  it('switched off, hides the join window and the camera rule, and sends it', async () => {
    await render(null);
    await act(async () => attendanceSwitch().click());
    expect(attendanceSwitch().getAttribute('aria-checked')).toBe('false');
    expect(camera()).toBeNull();
    expect(window()).toBeNull();
    const name = document.body.querySelector<HTMLInputElement>('#standingName')!;
    await act(async () => {
      const set = Object.getOwnPropertyDescriptor(HTMLInputElement.prototype, 'value')!.set!;
      set.call(name, 'Coffee');
      name.dispatchEvent(new Event('input', { bubbles: true }));
    });
    await act(async () => submit().click());
    expect(state.sent).toHaveLength(1);
    expect(state.sent[0].body.takeAttendance).toBe(false);
  });

  it('shows a stand-up as it is, and switched back on the fields return', async () => {
    await render(scrum);
    expect(attendanceSwitch().getAttribute('aria-checked')).toBe('false');
    expect(camera()).toBeNull();
    await act(async () => attendanceSwitch().click());
    expect(camera()).toBeTruthy();
    expect(window()).toBeTruthy();
    await act(async () => submit().click());
    expect(state.sent[0]).toMatchObject({ kind: 'update', body: { takeAttendance: true } });
  });
});

// A stand-up that writes itself: whoever manages one can switch the drafts
// off for it. On for a new one, and for one from before the switch.
describe('Draft updates in the stand-up dialog', () => {
  const drafts = () => document.body.querySelector<HTMLButtonElement>('#standingDrafts')!;

  it('is on for a new stand-up and for one that says nothing of it', async () => {
    await render(null);
    expect(drafts().getAttribute('aria-checked')).toBe('true');
    expect(document.body.textContent).toContain('Draft everybody’s update');
    act(() => root?.unmount());
    host?.remove();
    await render(scrum);
    expect(drafts().getAttribute('aria-checked')).toBe('true');
  });

  it('switched off, sends it', async () => {
    await render({ ...scrum, draftsOn: true });
    await act(async () => drafts().click());
    expect(drafts().getAttribute('aria-checked')).toBe('false');
    await act(async () => submit().click());
    expect(state.sent[0]).toMatchObject({ kind: 'update', body: { draftsOn: false } });
  });
});
