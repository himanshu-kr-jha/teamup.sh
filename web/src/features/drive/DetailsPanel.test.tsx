// @vitest-environment happy-dom
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import type { DriveEvent, DriveSharing } from './api';
import { DetailsPanel } from './DetailsPanel';
import { byName, cleanup, click, driveItem, render, settle } from './testing';

// The details panel (ticket 11): what the app already knows of a file or
// folder, beside the table: owner, modified, size, location, who has access.

const sharing = vi.fn<(id: string) => Promise<{ data: DriveSharing }>>();
const activity = vi.fn<(id: string) => Promise<{ data: { events: DriveEvent[] } }>>();

vi.mock('./api', async (importOriginal) => {
  const real = await importOriginal<typeof import('./api')>();
  return { ...real, driveApi: { ...real.driveApi, sharing: (id: string) => sharing(id), activity: (id: string) => activity(id) } };
});

beforeEach(() => {
  sharing.mockReset();
  activity.mockReset();
  activity.mockResolvedValue({ data: { events: [] } });
});
afterEach(cleanup);

const PATH = [
  { id: 'r', name: 'My files' },
  { id: 'f1', name: 'Release 2.14' },
];

describe('DetailsPanel', () => {
  it('names the item and lists what is known of it', async () => {
    sharing.mockResolvedValue({ data: { owner: { id: 'u1', name: 'Mia Kapoor' }, linkAccess: 'none', grants: [] } });
    const host = await render(<DetailsPanel item={driveItem()} path={PATH} onClose={vi.fn()} />);
    expect(host.querySelector('h2')?.textContent).toBe('Details');
    expect(host.querySelector('h3')?.textContent).toBe('Release notes 2.14.pdf');
    const terms = Array.from(host.querySelectorAll('dt')).map((d) => d.textContent);
    const values = Array.from(host.querySelectorAll('dd')).map((d) => d.textContent);
    expect(terms).toEqual(['Owner', 'Modified', 'Size', 'Location']);
    expect(values[0]).toBe('Mia Kapoor');
    expect(values[2]).toBe('412 KB');
    expect(values[3]).toBe('My files / Release 2.14');
  });

  it('says who has access, from the sharing the app already reads', async () => {
    sharing.mockResolvedValue({
      data: {
        owner: { id: 'u1', name: 'Mia Kapoor' },
        linkAccess: 'viewer',
        grants: [{ id: 'g', user: null, team: { id: 't', name: 'Platform team' }, role: 'viewer', inherited: false, fromFolder: null }],
      },
    });
    const host = await render(<DetailsPanel item={driveItem({ id: 'x9' })} path={PATH} onClose={vi.fn()} />);
    await settle();
    expect(sharing).toHaveBeenCalledWith('x9');
    expect(host.querySelector('[data-testid="details-access"]')?.textContent).toContain(
      'Mia Kapoor and Platform team · Anyone with the link can view'
    );
  });

  it('says everyone in the team has it when it is in a team folder, and no blank owner', async () => {
    sharing.mockResolvedValue({ data: { owner: { id: '', name: '' }, linkAccess: 'none', grants: [] } });
    const host = await render(
      <DetailsPanel item={driveItem({ kind: 'folder', name: 'Platform', ownerName: '' })} path={[]} everyone="Everyone in Platform" onClose={vi.fn()} />
    );
    await settle();
    expect(Array.from(host.querySelectorAll('dt')).map((d) => d.textContent)).not.toContain('Owner');
    expect(host.querySelector('[data-testid="details-access"]')?.textContent).toContain('Everyone in Platform');
  });

  it('offers Manage access only to someone who may change the sharing', async () => {
    sharing.mockResolvedValue({ data: { owner: { id: 'u1', name: 'Mia Kapoor' }, linkAccess: 'none', grants: [] } });
    const onManage = vi.fn();
    const host = await render(<DetailsPanel item={driveItem()} path={PATH} onClose={vi.fn()} onManage={onManage} />);
    await click(byName('button', 'Manage access', host));
    expect(onManage).toHaveBeenCalledTimes(1);
    cleanup();

    const viewer = await render(<DetailsPanel item={driveItem({ role: 'viewer' })} path={PATH} onClose={vi.fn()} />);
    expect(byName('button', 'Manage access', viewer)).toBeNull();
  });

  it('says so when who has access cannot be read, with Retry', async () => {
    sharing.mockRejectedValueOnce(new Error('down'));
    const host = await render(<DetailsPanel item={driveItem()} path={PATH} onClose={vi.fn()} />);
    await settle();
    expect(host.textContent).toContain('Could not load who has access.');
    sharing.mockResolvedValue({ data: { owner: { id: 'u1', name: 'Mia Kapoor' }, linkAccess: 'none', grants: [] } });
    await click(byName('button', 'Retry', host));
    await settle();
    expect(host.querySelector('[data-testid="details-access"]')?.textContent).toContain('Only Mia Kapoor');
  });

  it('closes from its own button', async () => {
    sharing.mockResolvedValue({ data: { owner: { id: 'u1', name: 'Mia Kapoor' }, linkAccess: 'none', grants: [] } });
    const onClose = vi.fn();
    const host = await render(<DetailsPanel item={driveItem()} path={PATH} onClose={onClose} />);
    await click(byName('button', 'Close details', host));
    expect(onClose).toHaveBeenCalledTimes(1);
  });

  it('counts what is chosen when several are', async () => {
    const host = await render(<DetailsPanel item={null} count={3} path={PATH} onClose={vi.fn()} />);
    expect(host.textContent).toContain('3 items selected');
    expect(sharing).not.toHaveBeenCalled();
  });

  it('shows a file\'s activity, newest first, as the board words it', async () => {
    sharing.mockResolvedValue({ data: { owner: { id: 'u1', name: 'Mia Kapoor' }, linkAccess: 'none', grants: [] } });
    activity.mockResolvedValue({
      data: {
        events: [
          { action: 'opened', actorName: 'Alice Archer', detail: '', at: '2026-12-30T10:02:00' },
          { action: 'sent', actorName: 'Mia Kapoor', detail: '# release', at: '2026-12-30T09:14:00' },
        ],
      },
    });
    const host = await render(<DetailsPanel item={driveItem({ id: 'a1' })} path={PATH} onClose={vi.fn()} />);
    await settle();
    expect(activity).toHaveBeenCalledWith('a1');
    const lines = Array.from(host.querySelectorAll('[data-testid="details-activity"] li')).map((l) => l.textContent);
    expect(lines).toHaveLength(2);
    expect(lines[0]).toContain('Alice opened it');
    expect(lines[1]).toContain('Mia sent it to # release');
  });

  it('says only the time of what happened today, as the board does', async () => {
    sharing.mockResolvedValue({ data: { owner: { id: 'u1', name: 'Mia Kapoor' }, linkAccess: 'none', grants: [] } });
    const today = new Date();
    today.setHours(9, 14, 0, 0);
    activity.mockResolvedValue({ data: { events: [{ action: 'sent', actorName: 'Mia Kapoor', detail: '# release', at: today.toISOString() }] } });
    const host = await render(<DetailsPanel item={driveItem({ id: 'a2' })} path={PATH} onClose={vi.fn()} />);
    await settle();
    const line = host.querySelector('[data-testid="details-activity"] li')?.textContent;
    expect(line).toBe('Mia sent it to # release · 09:14');
  });
});
