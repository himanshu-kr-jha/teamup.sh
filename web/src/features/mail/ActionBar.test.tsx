// @vitest-environment happy-dom
import { afterEach, describe, expect, it, vi } from 'vitest';
import { act } from 'react';
import { ActionBar, type ConversationActions } from './Conversation';
import { cleanup, click, render, settle } from '../feeds/testing';
import type { FolderKey } from './list';

function actions(): ConversationActions {
  return {
    archive: vi.fn(),
    trash: vi.fn(),
    spam: vi.fn(),
    notSpam: vi.fn(),
    markUnread: vi.fn(),
    toInbox: vi.fn(),
    toArchive: vi.fn(),
    download: vi.fn(),
    makeTask: vi.fn(),
    share: vi.fn(),
  };
}

const names = () => Array.from(document.querySelectorAll('[role="toolbar"] button')).map((b) => b.getAttribute('aria-label'));

async function openMore() {
  const more = document.querySelector('button[aria-label="More"]')!;
  await act(async () => {
    more.dispatchEvent(new PointerEvent('pointerdown', { bubbles: true, button: 0, pointerType: 'mouse' } as PointerEventInit));
  });
  await settle();
  return Array.from(document.querySelectorAll('[role="menuitem"]')).map((m) => m.textContent?.trim());
}

afterEach(cleanup);

describe('ActionBar', () => {
  it('names the Inbox actions in one bar: Archive, Move to trash, Report spam, Mark unread, Make a task, Share to chat and More', async () => {
    await render(<ActionBar folder="inbox" actions={actions()} />);
    expect(document.querySelector('[role="toolbar"]')?.getAttribute('aria-label')).toBe('Conversation actions');
    expect(names()).toEqual(['Archive', 'Move to trash', 'Report spam', 'Mark unread', 'Make a task', 'Share to chat', 'More']);
  });

  it('draws Spam as the board warning sign and says the keys of Archive and Move to trash in their titles', async () => {
    await render(<ActionBar folder="inbox" actions={actions()} />);
    const spam = document.querySelector('button[aria-label="Report spam"]')!;
    expect(spam.querySelector('svg')?.getAttribute('class')).toContain('lucide-octagon-alert');
    expect(document.querySelector('button[aria-label="Archive"]')?.getAttribute('title')).toBe('Archive · E');
    expect(document.querySelector('button[aria-label="Move to trash"]')?.getAttribute('title')).toBe('Move to trash · #');
  });

  it('offers Not spam in Spam, and no spam button in Sent or Drafts', async () => {
    await render(<ActionBar folder="junk" actions={actions()} />);
    expect(names()).toContain('Not spam');
    expect(names()).not.toContain('Report spam');
    cleanup();
    for (const f of ['sent', 'drafts'] as FolderKey[]) {
      await render(<ActionBar folder={f} actions={actions()} />);
      expect(names()).not.toContain('Report spam');
      cleanup();
    }
  });

  it('keeps Make a task and Share to chat in the More menu, and each button does its own thing', async () => {
    const a = actions();
    await render(<ActionBar folder="inbox" actions={a} />);
    await click(document.querySelector('button[aria-label="Archive"]'));
    expect(a.archive).toHaveBeenCalledTimes(1);
    await click(document.querySelector('button[aria-label="Mark unread"]'));
    expect(a.markUnread).toHaveBeenCalledTimes(1);
    const items = await openMore();
    expect(items).toEqual(expect.arrayContaining(['Make a task', 'Share to chat', 'Download message']));
    expect(items).not.toContain('Save attachments to Drive');
  });
});
