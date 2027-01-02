// @vitest-environment happy-dom
import { MemoryRouter } from 'react-router-dom';
import { afterEach, describe, expect, it, vi } from 'vitest';
import { byText, cleanup, click, render, settle } from '../feeds/testing';
import type { HealthReport, HealthSettings } from '@/shared/api/client';

const api = vi.hoisted(() => ({ get: vi.fn(), settings: vi.fn(), saveSettings: vi.fn(), sendNow: vi.fn() }));
vi.mock('@/shared/api/client', () => ({ healthApi: api }));
vi.mock('@/features/settings/SettingsShell', () => ({ SettingsActions: ({ children }: { children: unknown }) => children }));

import { HealthTab } from './HealthTab';

const report: HealthReport = {
  from: '2026-12-28T09:00:00Z',
  to: '2027-01-04T09:00:00Z',
  people: {
    notSignedIn: [{ id: 'u1', name: 'Pat Lee', email: 'pat@example.test', lastSignIn: '2026-12-20T09:00:00Z' }],
    notSignedInCount: 1,
    neverJoined: [],
    neverJoinedCount: 0,
  },
  tasks: { overdue: 3, stale: 1, projects: [{ id: 'p1', key: 'PHO', name: 'Photon', overdue: 3, stale: 1, link: '/tasks?view=all&projects=PHO' }] },
  standups: [{ id: 's1', name: 'Platform', present: 6, expected: 10, rate: 60, link: '/calls/standing/s1/attendance' }],
  storage: { usedBytes: 5_000_000, quotaBytes: 10_000_000, growthBytes: 1_000_000 },
  unscanned: 2,
  mail: null,
  emailFailed: 0,
  pushFailed: 4,
  server: { diskTotalBytes: 100_000_000_000, diskFreeBytes: 60_000_000_000, databaseBytes: 50_000_000 },
  jobs: [],
  leave: [],
  leaveCount: 0,
  lines: [
    { key: 'overdue', tone: 'warn', text: '3 tasks are overdue', link: '/tasks?view=all&projects=PHO', count: 3 },
    { key: 'push', tone: 'warn', text: '4 notifications did not reach a phone or browser', link: '/organization?tab=system', count: 4 },
  ],
};
const settings: HealthSettings = { emailOn: true, weekday: 1, time: '09:00', timeZone: 'Asia/Kolkata', lastSent: null, canSend: true };

afterEach(cleanup);

describe('HealthTab', () => {
  it('shows the numbers and links each line to where it is put right', async () => {
    api.get.mockResolvedValue({ data: report });
    api.settings.mockResolvedValue({ data: settings });
    await render(
      <MemoryRouter>
        <HealthTab />
      </MemoryRouter>
    );
    await settle();
    expect(document.querySelector('[data-testid="health-week"]')?.textContent).toContain('every Monday at 09:00');
    expect(document.querySelector('[data-testid="health-stat-overdue"]')?.textContent).toContain('3');
    expect(document.querySelector('[data-testid="health-stat-standups"]')?.textContent).toContain('60%');
    expect(document.querySelector('[data-testid="health-stat-storage"]')?.textContent).toContain('50%');
    const line = document.querySelector('[data-testid="health-line-overdue"]');
    expect(line?.querySelector('a')?.getAttribute('href')).toBe('/tasks?view=all&projects=PHO');
    // No Mail row on a server without Mail.
    expect(document.body.textContent).not.toContain('Mail messages not sent');
  });

  it('says so when nothing needs attention, and emails it on asking', async () => {
    api.get.mockResolvedValue({ data: { ...report, lines: [] } });
    api.settings.mockResolvedValue({ data: settings });
    api.sendNow.mockResolvedValue({});
    await render(
      <MemoryRouter>
        <HealthTab />
      </MemoryRouter>
    );
    await settle();
    expect(document.querySelector('[data-testid="health-all-clear"]')).not.toBeNull();
    await click(byText('button', 'Email me now'));
    expect(api.sendNow).toHaveBeenCalledTimes(1);
  });

  it('says when the weekly email settings cannot be read, instead of leaving the card out', async () => {
    api.get.mockResolvedValue({ data: report });
    api.settings.mockRejectedValue(new Error('down'));
    await render(
      <MemoryRouter>
        <HealthTab />
      </MemoryRouter>
    );
    await settle();
    const card = document.querySelector('[data-testid="health-weekly-email"]');
    expect(card?.textContent).toContain('could not be read');
  });

  it('says when the health check cannot be read', async () => {
    api.get.mockRejectedValue(new Error('down'));
    api.settings.mockResolvedValue({ data: settings });
    await render(
      <MemoryRouter>
        <HealthTab />
      </MemoryRouter>
    );
    await settle();
    expect(document.querySelector('[role="alert"]')?.textContent).toContain('health check');
  });

  it('warns in the weekly email card when TeamUp cannot send email yet', async () => {
    api.get.mockResolvedValue({ data: report });
    api.settings.mockResolvedValue({ data: { ...settings, canSend: false } });
    await render(
      <MemoryRouter>
        <HealthTab />
      </MemoryRouter>
    );
    await settle();
    const card = document.querySelector('[data-testid="health-weekly-email"]');
    expect(card?.textContent).toContain('cannot send email yet');
    expect(card?.querySelector('a[href="/organization?tab=email"]')).not.toBeNull();
  });
});
