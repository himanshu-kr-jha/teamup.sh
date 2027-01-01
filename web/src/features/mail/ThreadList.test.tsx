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
