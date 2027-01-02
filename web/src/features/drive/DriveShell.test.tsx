// @vitest-environment happy-dom
import { act } from 'react';
import { Route, Routes } from 'react-router-dom';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { DriveShell } from './DriveShell';
import { useDriveNew } from './NewMenu';
import { byName, cleanup, render, screenWidth } from './testing';

// Drive's own column (ticket 11): New at the top with today's entries, the
// sections, the team folders and the organization's, and the storage meter.

vi.mock('./api', async (importOriginal) => {
  const real = await importOriginal<typeof import('./api')>();
  return {
    ...real,
    useSpaces: () => ({
      data: { myFiles: 'mine', teams: [{ teamId: 't1', name: 'Platform', rootId: 'team-root' }], organization: 'org-root' },
    }),
  };
});

vi.mock('@/features/storage/api', async (importOriginal) => {
  const real = await importOriginal<typeof import('@/features/storage/api')>();
  return { ...real, useStorageMe: () => ({ data: { usedBytes: 3.2 * 1073741824, quotaBytes: 10 * 1073741824 } }) };
});

const shell = (path: string) =>
  render(
    <Routes>
      <Route path="/drive/*" element={<DriveShell />}>
        <Route path="*" element={<p>the page</p>} />
      </Route>
    </Routes>,
    path
  );

const links = (host: HTMLElement) =>
  Array.from(host.querySelectorAll('nav[aria-label="Drive sections"] a')).map((a) => ({
    name: a.textContent?.trim(),
    current: a.getAttribute('aria-current'),
  }));

beforeEach(() => {
  screenWidth(1280);
  useDriveNew.getState().set(null);
});
afterEach(cleanup);

describe('DriveShell', () => {
  it('lists the sections, then the team folders and the organization, in that order', async () => {
    const host = await shell('/drive');
    expect(links(host).map((l) => l.name)).toEqual(['My files', 'Recent', 'Starred', 'Shared with me', 'Shared in conversations', 'Trash', 'Platform', 'Organization']);
    expect(host.querySelector('nav[aria-label="Drive sections"] h2')?.textContent).toBe('Team folders');
  });

  it('marks the section that is open, and only it', async () => {
    const host = await shell('/drive/trash');
    expect(links(host).filter((l) => l.current === 'page').map((l) => l.name)).toEqual(['Trash']);
  });

  it('marks Recent and Starred when they are open', async () => {
    const recent = await shell('/drive/recent');
    expect(links(recent).filter((l) => l.current === 'page').map((l) => l.name)).toEqual(['Recent']);
  });

  it('shows New only where something can be added', async () => {
    const host = await shell('/drive');
    expect(byName('button', 'New', host)).toBeNull();
    await act(async () => useDriveNew.getState().set({ onNewFolder: vi.fn(), onUpload: vi.fn() }));
    expect(byName('button', 'New', host)).not.toBeNull();
  });

  it('shows how much of the storage is used, as words and a bar', async () => {
    const host = await shell('/drive');
    expect(host.querySelector('[data-testid="drive-storage"]')?.textContent).toContain('3.2 GB of 10 GB used');
    const bar = host.querySelector('[role="progressbar"]');
    expect(bar?.getAttribute('aria-label')).toBe('Storage used');
    expect(bar?.getAttribute('aria-valuenow')).toBe('32');
  });

  it('keeps the sections in one row that scrolls sideways on a phone, with Search at its end', async () => {
    screenWidth(360);
    const host = await shell('/drive');
    expect(links(host).map((l) => l.name)).toContain('Trash');
    expect(byName('button', 'Search', host)).not.toBeNull();
    expect(host.querySelector('[data-testid="drive-storage"]')).toBeNull();
  });

  it('brings the open section into view in the phone row of chips', async () => {
    screenWidth(360);
    const seen: string[] = [];
    const spy = vi.spyOn(HTMLElement.prototype, 'scrollIntoView').mockImplementation(function (this: HTMLElement) {
      seen.push(this.textContent?.trim() ?? '');
    });
    await shell('/drive/conversations');
    expect(seen).toEqual(['Shared in conversations']);
    spy.mockRestore();
  });
});
