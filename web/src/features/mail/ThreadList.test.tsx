// @vitest-environment happy-dom
import { afterEach, describe, expect, it, vi } from 'vitest';
import { act } from 'react';
import { MemoryRouter } from 'react-router-dom';
import { ThreadList } from './ThreadList';
import { cleanup, click, render } from '../feeds/testing';
import type { FolderKey } from './list';

const show = (over: { loading?: boolean; error?: unknown; q?: string; folder?: FolderKey; onRetry?: () => void } = {}) =>
  render(
    <MemoryRouter>
      <ThreadList
        box="me"
        folder={over.folder ?? 'inbox'}
        items={[]}
        q={over.q ?? ''}
        cursorId={null}
        loading={over.loading ?? false}
        error={over.error ?? null}
        hasMore={false}
        loadingMore={false}
        onMore={() => undefined}
        onRetry={over.onRetry ?? (() => undefined)}
        onArchive={() => undefined}
      />
    </MemoryRouter>
  );

const text = () => document.body.textContent ?? '';
const skeletonRows = () => document.querySelectorAll('ul[aria-busy="true"] li').length;

afterEach(cleanup);

describe('the conversation list', () => {
  it('shows nothing for a short wait, then rows in the shape of the list', async () => {
    await show({ loading: true });
    expect(document.querySelector('ul[aria-busy="true"]')?.getAttribute('aria-label')).toBe('Conversations');
    expect(skeletonRows()).toBe(0);
    await act(async () => {
      await new Promise((r) => setTimeout(r, 350));
    });
    expect(skeletonRows()).toBeGreaterThan(0);
  });

  it('says what an empty folder is for, worded apart from a search that found nothing', async () => {
    await show({ folder: 'trash' });
    expect(text()).toContain('Nothing here');
    expect(text()).toContain('Trash is empty');
    cleanup();
    await show({ q: 'invoice' });
    expect(text()).toContain('No results');
    expect(text()).not.toContain('Nothing here');
  });

  it('says why the mail could not load, and Try again asks again', async () => {
    const onRetry = vi.fn();
    await show({ error: { response: { status: 500, data: {} } }, onRetry });
    const alert = document.querySelector('[role="alert"]');
    expect(alert?.textContent).toContain('Could not load your mail');
    const again = Array.from(alert!.querySelectorAll('button')).find((b) => b.textContent?.includes('Try again'));
    await click(again ?? null);
    expect(onRetry).toHaveBeenCalledTimes(1);
  });
});

describe('a row on a laptop (MailMain board)', () => {
  const item = {
    id: 't1',
    subject: 'Release notes',
    from: [{ name: 'Mia Kapoor', address: 'mia@outside.test' }],
    snippet: 'Final draft',
    receivedAt: new Date().toISOString(),
    unread: true,
    hasAttachments: false,
    count: 1,
  };
  it('offers Archive, Move to trash and Mark read beside the row, outside its link', async () => {
    const onArchive = vi.fn();
    const onTrash = vi.fn();
    const onMark = vi.fn();
    await render(
      <MemoryRouter>
        <ThreadList
          box="me"
          folder="inbox"
          items={[item]}
          q=""
          cursorId={null}
          loading={false}
          error={null}
          hasMore={false}
          loadingMore={false}
          onMore={() => undefined}
          onRetry={() => undefined}
          onArchive={onArchive}
          onTrash={onTrash}
          onMark={onMark}
        />
      </MemoryRouter>
    );
    const tools = document.querySelector('[role="group"][aria-label="Actions for Release notes"]')!;
    expect(tools).not.toBeNull();
    expect(tools.closest('a')).toBeNull();
    const button = (name: string) => Array.from(tools.querySelectorAll('button')).find((b) => b.getAttribute('aria-label') === name)!;
    expect(button('Archive').getAttribute('title')).toBe('Archive · E');
    expect(button('Move to trash').getAttribute('title')).toBe('Move to trash · #');
    expect(button('Mark read').getAttribute('title')).toBe('Mark read · Shift+I');
    await click(button('Archive'));
    expect(onArchive).toHaveBeenCalledWith('t1');
    await click(button('Move to trash'));
    expect(onTrash).toHaveBeenCalledWith('t1');
    await click(button('Mark read'));
    expect(onMark).toHaveBeenCalledWith('t1', true);
  });
});

describe('the subject line (MailMain and PhoneMail boards)', () => {
  it('runs the subject and the start of the mail on as one line on a laptop, cut once at its end, with the clip outside it', async () => {
    await render(
      <MemoryRouter>
        <ThreadList
          box="me"
          folder="inbox"
          items={[{ id: 't2', subject: 'Release notes', from: [{ name: 'Mia Kapoor', address: 'mia@outside.test' }], snippet: 'Final draft', receivedAt: new Date().toISOString(), unread: true, hasAttachments: true, count: 1 }]}
          q=""
          cursorId={null}
          loading={false}
          error={null}
          hasMore={false}
          loadingMore={false}
          onMore={() => undefined}
          onRetry={() => undefined}
          onArchive={() => undefined}
        />
      </MemoryRouter>
    );
    const line = document.querySelector('[data-testid="mail-row-line"]')!;
    expect(line.textContent).toContain('Release notes');
    expect(line.textContent).toContain('Final draft');
    // One cut for both on a laptop, none that holds the subject to part of the row.
    expect(line.className).toContain('lg:truncate');
    expect(line.innerHTML).not.toContain('max-w-[70%]');
    // The snippet is written once, so it is read once.
    expect(document.body.textContent!.split('Final draft').length - 1).toBe(1);
    expect(line.querySelector('svg')).toBeNull();
  });
});

describe('choosing several rows (MailMain board)', () => {
  it('has a box to choose each row, outside its link, that says whose it is', async () => {
    const onSelect = vi.fn();
    const item = {
      id: 't9',
      subject: 'Statement',
      from: [{ name: 'Bank of Kolkata', address: 'alerts@bank.test' }],
      snippet: '',
      receivedAt: new Date().toISOString(),
      unread: false,
      hasAttachments: false,
      count: 1,
    };
    await render(
      <MemoryRouter>
        <ThreadList
          box="me"
          folder="inbox"
          items={[item]}
          q=""
          cursorId={null}
          loading={false}
          error={null}
          hasMore={false}
          loadingMore={false}
          onMore={() => undefined}
          onRetry={() => undefined}
          onArchive={() => undefined}
          selected={new Set()}
          onSelect={onSelect}
        />
      </MemoryRouter>
    );
    const box = document.querySelector('input[type="checkbox"][aria-label="Select Bank of Kolkata"]') as HTMLInputElement;
    expect(box).not.toBeNull();
    expect(box.closest('a')).toBeNull();
    await click(box);
    expect(onSelect).toHaveBeenCalledWith('t9');
  });
});
