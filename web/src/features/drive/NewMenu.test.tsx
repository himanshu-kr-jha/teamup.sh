// @vitest-environment happy-dom
import { afterEach, describe, expect, it, vi } from 'vitest';
import { NewMenu } from './NewMenu';
import { byName, cleanup, click, names, openMenu, render } from './testing';

// Drive's New menu (ticket 11): today's three ways to add something, in one
// place at the top of Drive's column, and from the round button on a phone.

afterEach(cleanup);

describe('NewMenu', () => {
  it('offers a new folder, files and a folder, in that order', async () => {
    const onNewFolder = vi.fn();
    const onUpload = vi.fn();
    const onUploadFolder = vi.fn();
    await render(<NewMenu actions={{ onNewFolder, onUpload, onUploadFolder }} />);
    const trigger = byName('button', 'New');
    expect(trigger).not.toBeNull();
    await openMenu(trigger);
    expect(names('menuitem')).toEqual(['New folder', 'Upload files', 'Upload a folder']);

    await click(byName('menuitem', 'Upload files'));
    expect(onUpload).toHaveBeenCalledTimes(1);
    expect(onNewFolder).not.toHaveBeenCalled();
  });

  it('leaves out a folder upload where the browser cannot choose one', async () => {
    await render(<NewMenu actions={{ onNewFolder: vi.fn(), onUpload: vi.fn() }} />);
    await openMenu(byName('button', 'New'));
    expect(names('menuitem')).toEqual(['New folder', 'Upload files']);
  });

  it('is a round button on a phone, with the same name and menu', async () => {
    const onNewFolder = vi.fn();
    const host = await render(<NewMenu fab actions={{ onNewFolder, onUpload: vi.fn() }} />);
    const fab = host.querySelector('[data-testid="drive-new-fab"]');
    expect(fab?.getAttribute('aria-label')).toBe('New');
    await openMenu(fab);
    await click(byName('menuitem', 'New folder'));
    expect(onNewFolder).toHaveBeenCalledTimes(1);
  });
});
