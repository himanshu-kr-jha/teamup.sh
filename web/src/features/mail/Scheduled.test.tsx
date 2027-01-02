// @vitest-environment happy-dom
import { afterEach, describe, expect, it, vi } from 'vitest';
import { MemoryRouter } from 'react-router-dom';
import { cleanup, click, render, settle } from '../feeds/testing';

const openDraft = vi.fn();
vi.mock('./composeOpen', () => ({ openDraft: (box: string, id: string) => openDraft(box, id) }));
vi.mock('./composeApi', async (orig) => {
  const real = await orig<typeof import('./composeApi')>();
  return {
    ...real,
    composeApi: {
      ...real.composeApi,
      scheduled: vi.fn(async () => [
        { id: 's1', draftId: 'd1', sendAt: new Date(Date.now() + 3_600_000).toISOString(), subject: 'Plan', to: ['kim@x.test'], failure: '', failedAt: null },
      ]),
    },
  };
});

import { ScheduledPane } from './Scheduled';

afterEach(() => {
  cleanup();
  openDraft.mockReset();
});

describe('the Scheduled folder', () => {
  it('opens a waiting message to edit it, keeping its time', async () => {
    await render(
      <MemoryRouter>
        <ScheduledPane box="me" />
      </MemoryRouter>
    );
    await settle();
    const row = document.querySelector('[data-testid="scheduled-row"]');
    expect(row?.textContent).toContain('Plan');
    const edit = Array.from(row!.querySelectorAll('button')).find((b) => b.textContent?.includes('Edit'));
    await click(edit ?? null);
    expect(openDraft).toHaveBeenCalledWith('me', 'd1');
  });
});
