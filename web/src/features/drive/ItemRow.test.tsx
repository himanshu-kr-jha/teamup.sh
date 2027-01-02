// @vitest-environment happy-dom
import { act } from 'react';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { ItemCard, ItemRow, ListHeader, type RowActions } from './ItemRow';
import { useAuthStore } from '@/shared/store/authStore';
import { byName, cleanup, click, driveItem, names, openMenu, render, screenWidth } from './testing';

// A row of Drive's table and the table's header (ticket 11): today's actions,
// in the order the boards draw them, as a menu on a laptop and a sheet from
// the foot of a phone; the header's columns sort the list.

afterEach(cleanup);

const everything = (): Required<Pick<RowActions, 'onOpen' | 'onShare' | 'onRename' | 'onMove' | 'onDownload' | 'onSendTo' | 'onSaveForLater' | 'onTrash' | 'onDetails'>> => ({
  onOpen: vi.fn(),
  onShare: vi.fn(),
  onRename: vi.fn(),
  onMove: vi.fn(),
  onDownload: vi.fn(),
  onSendTo: vi.fn(),
  onSaveForLater: vi.fn(),
  onTrash: vi.fn(),
  onDetails: vi.fn(),
});

const ORDER = ['Open', 'Send to...', 'Save for later', 'Share', 'Download', 'Rename', 'Move', 'Details', 'Move to trash'];

describe('ItemRow on a laptop', () => {
  beforeEach(() => screenWidth(1280));

  it('shows the name, owner, when and size in their own cells', async () => {
    const host = await render(
      <div role="grid">
        <ItemRow item={driveItem({ ownerName: 'Alice Archer' })} actions={everything()} />
      </div>
    );
    const cells = Array.from(host.querySelectorAll('[role="gridcell"]')).map((c) => c.textContent?.trim());
    expect(cells).toContain('Alice Archer');
    expect(cells).toContain('412 KB');
  });

  it('lines the size up on the left under its heading, as the Drive board draws it', async () => {
    const host = await render(
      <div role="grid">
        <ListHeader />
        <ItemRow item={driveItem({ ownerName: 'Alice Archer' })} actions={everything()} />
      </div>
    );
    const size = Array.from(host.querySelectorAll('[role="gridcell"]')).find((c) => c.textContent?.trim() === '412 KB')!;
    expect(size.className).toContain('text-left');
    expect(size.className).not.toContain('text-right');
    const heading = Array.from(host.querySelectorAll('[role="columnheader"]')).find((c) => c.textContent?.trim().startsWith('Size'))!;
    expect(heading.className).not.toContain('justify-end');
  });

  it('says You for what the person owns, and when it changed in full, as the board draws it', async () => {
    useAuthStore.setState({ user: { ...(useAuthStore.getState().user ?? ({} as never)), id: 'me', name: 'Asha Patel' } as never });
    const today = new Date();
    today.setHours(10, 40, 0, 0);
    const host = await render(
      <div role="grid">
        <ItemRow item={driveItem({ ownerName: 'Asha Patel', role: 'owner', updatedAt: today.toISOString() })} actions={everything()} />
      </div>
    );
    const cells = Array.from(host.querySelectorAll('[role="gridcell"]')).map((c) => c.textContent?.trim());
    expect(cells).toContain('You');
    expect(cells).toContain('Today, 10:40');
  });

  it("offers today's actions in the menu, in the boards' order", async () => {
    const actions = everything();
    await render(
      <div role="grid">
        <ItemRow item={driveItem()} actions={actions} />
      </div>
    );
    await openMenu(byName('button', 'More actions for Release notes 2.14.pdf'));
    expect(names('menuitem')).toEqual(ORDER);
    await click(byName('menuitem', 'Details'));
    expect(actions.onDetails).toHaveBeenCalledTimes(1);
  });

  it('leaves out what the person may not do', async () => {
    await render(
      <div role="grid">
        <ItemRow item={driveItem({ role: 'viewer' })} actions={{ onOpen: vi.fn(), onDownload: vi.fn() }} />
      </div>
    );
    await openMenu(byName('button', 'More actions for Release notes 2.14.pdf'));
    expect(names('menuitem')).toEqual(['Open', 'Download']);
  });

  it('marks a chosen row for screen readers and draws it in the tint', async () => {
    const host = await render(
      <div role="grid">
        <ItemRow item={driveItem()} selected onSelect={vi.fn()} actions={everything()} />
      </div>
    );
    const row = host.querySelector('[role="row"]')!;
    expect(row.getAttribute('aria-selected')).toBe('true');
    expect(row.className).toContain('bg-primary-subtle');
  });
});

describe('ItemRow on a phone', () => {
  beforeEach(() => screenWidth(360));

  it('opens a sheet from the foot of the screen with the file, its facts, and the same actions as buttons', async () => {
    const actions = everything();
    await render(
      <div role="grid">
        <ItemRow item={driveItem()} actions={actions} />
      </div>
    );
    await click(byName('button', 'More actions for Release notes 2.14.pdf'));
    const sheet = document.querySelector('[role="dialog"]');
    expect(sheet).not.toBeNull();
    expect(sheet!.textContent).toContain('Release notes 2.14.pdf');
    expect(sheet!.querySelector('[data-testid="sheet-facts"]')?.textContent).toMatch(/^412 KB · Mia Kapoor · Today, \d\d:\d\d$/);
    const buttons = Array.from(sheet!.querySelectorAll('[data-testid="sheet-action"]')).map((b) => b.textContent?.trim());
    expect(buttons).toEqual(ORDER.filter((a) => a !== 'Details'));

    await click(byName('button', 'Move to trash', sheet!));
    expect(actions.onTrash).toHaveBeenCalledTimes(1);
    expect(document.querySelector('[role="dialog"]')).toBeNull();
  });
});

describe('ListHeader', () => {
  it('gives every cell of the header row the column header role', async () => {
    const host = await render(<ListHeader allSelected={false} onSelectAll={vi.fn()} />);
    const row = host.querySelector('[role="row"]')!;
    const roles = Array.from(row.children).map((c) => c.getAttribute('role'));
    expect(roles.every((r) => r === 'columnheader')).toBe(true);
  });

  it('names the columns for screen readers', async () => {
    const host = await render(<ListHeader />);
    expect(names('columnheader', host).filter(Boolean)).toEqual(['Name', 'Owner', 'Modified', 'Size', 'Actions']);
  });

  it('sorts by a column when it is pressed, and says how it is sorted', async () => {
    const onSort = vi.fn();
    const host = await render(<ListHeader sort="name-asc" onSort={onSort} />);
    const headers = Array.from(host.querySelectorAll('[role="columnheader"]'));
    expect(headers.map((h) => h.getAttribute('aria-sort'))).toEqual([null, 'ascending', null, 'none', 'none', null]);
    await click(byName('button', 'Size', host));
    expect(onSort).toHaveBeenCalledWith('size-desc');
    await click(byName('button', 'Name', host));
    expect(onSort).toHaveBeenLastCalledWith('name-desc');
  });

  it('chooses every row at once, and none again', async () => {
    const onSelectAll = vi.fn();
    const host = await render(<ListHeader allSelected={false} onSelectAll={onSelectAll} />);
    const box = host.querySelector<HTMLInputElement>('input[type="checkbox"]')!;
    expect(box.getAttribute('aria-label')).toBe('Select all');
    await click(box);
    expect(onSelectAll).toHaveBeenCalledTimes(1);
  });

  it('shows the box half-ticked while only some rows are chosen', async () => {
    const host = await render(<ListHeader allSelected={false} someSelected onSelectAll={vi.fn()} />);
    const box = host.querySelector<HTMLInputElement>('input[type="checkbox"]')!;
    expect(box.indeterminate).toBe(true);
    expect(box.getAttribute('aria-checked')).toBe('mixed');
  });
});

describe('ItemCard, the grid view (Drive board)', () => {
  beforeEach(() => screenWidth(1280));

  it('shows the file as a tile with its name and facts, chooses it on a click and offers the same menu', async () => {
    const actions = everything();
    const onSelect = vi.fn();
    const host = await render(
      <div role="list">
        <ItemCard item={driveItem({ name: 'Release notes 2.14.pdf' })} actions={actions} onSelect={onSelect} />
      </div>
    );
    const card = host.querySelector('[data-testid="drive-card"]')!;
    expect(card.textContent).toContain('Release notes 2.14.pdf');
    expect(card.textContent).toContain('412 KB');
    await click(byName('button', 'Select Release notes 2.14.pdf', host));
    expect(onSelect).toHaveBeenCalled();
    await openMenu(byName('button', 'More actions for Release notes 2.14.pdf', host));
    expect(names('menuitem')).toEqual(ORDER);
  });
});

describe('the row from the keyboard and a right click (Drive board)', () => {
  beforeEach(() => screenWidth(1280));

  it('previews a file on Space, and a right click opens the same menu as ⋯', async () => {
    const actions = everything();
    const host = await render(
      <div role="grid">
        <ItemRow item={driveItem({ name: 'Release notes 2.14.pdf' })} actions={actions} />
      </div>
    );
    const row = host.querySelector('[data-testid="drive-row"]') as HTMLElement;
    await act(async () => {
      row.dispatchEvent(new KeyboardEvent('keydown', { key: ' ', bubbles: true }));
    });
    expect(actions.onOpen).toHaveBeenCalledTimes(1);
    await act(async () => {
      row.dispatchEvent(new MouseEvent('contextmenu', { bubbles: true, cancelable: true }));
    });
    await new Promise((r) => setTimeout(r, 0));
    expect(names('menuitem')).toEqual(ORDER);
  });
});
