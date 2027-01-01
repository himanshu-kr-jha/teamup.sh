// @vitest-environment happy-dom
import { afterEach, describe, expect, it, vi } from 'vitest';
import type { ConversationFile } from './api';
import { ConversationRow } from './ConversationsPage';
import { byName, cleanup, click, names, openMenu, render, screenWidth } from './testing';

// A file in Shared in conversations (ticket 11): the same row menu as My
// files, a menu on a laptop and a sheet from the foot of a phone.

afterEach(cleanup);

const file = (over: Partial<ConversationFile> = {}): ConversationFile => ({
  id: 'c1',
  kind: 'chat',
  name: 'Plan.pdf',
  sizeBytes: 2048,
  contentType: 'application/pdf',
  sentAt: new Date().toISOString(),
  where: '# release',
  canOpenSource: true,
  channelId: 'ch1',
  messageId: null,
  taskId: null,
  commentId: null,
  callId: null,
  ...over,
});

const handlers = () => ({ onPreview: vi.fn(), onDownload: vi.fn(), onOpenSource: vi.fn(), onSave: vi.fn(), onRemove: vi.fn() });
const ALL = ['Preview', 'Download', 'Open where it was sent', 'Save to My files', 'Remove from conversation'];

describe('ConversationRow', () => {
  it('offers its actions in a menu on a laptop', async () => {
    screenWidth(1280);
    await render(<ConversationRow file={file()} {...handlers()} />);
    await openMenu(byName('button', 'More actions for Plan.pdf'));
    expect(names('menuitem')).toEqual(ALL);
  });

  it('opens a sheet from the foot of a phone, naming the file, with its actions as buttons', async () => {
    screenWidth(360);
    const h = handlers();
    await render(<ConversationRow file={file()} {...h} />);
    await click(byName('button', 'More actions for Plan.pdf'));
    const sheet = document.querySelector('[role="dialog"]');
    expect(sheet?.textContent).toContain('Plan.pdf');
    expect(Array.from(sheet!.querySelectorAll('[data-testid="sheet-action"]')).map((b) => b.textContent?.trim())).toEqual(ALL);
    await click(byName('button', 'Save to My files', sheet!));
    expect(h.onSave).toHaveBeenCalledTimes(1);
    expect(document.querySelector('[role="dialog"]')).toBeNull();
  });

  it('leaves out going to the conversation on a phone once the person has left it', async () => {
    screenWidth(360);
    await render(<ConversationRow file={file({ canOpenSource: false })} {...handlers()} />);
    await click(byName('button', 'More actions for Plan.pdf'));
    const sheet = document.querySelector('[role="dialog"]')!;
    expect(Array.from(sheet.querySelectorAll('[data-testid="sheet-action"]')).map((b) => b.textContent?.trim())).not.toContain(
      'Open where it was sent'
    );
  });
});
