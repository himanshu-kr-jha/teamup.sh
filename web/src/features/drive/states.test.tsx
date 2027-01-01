// @vitest-environment happy-dom
import { act } from 'react';
import { afterEach, describe, expect, it, vi } from 'vitest';
import { DriveEmpty, ListSkeleton, LoadError } from './states';
import { byName, cleanup, click, render } from './testing';

// What every Drive page shows while it waits, when it fails and when there is
// nothing (ticket 11, "Done for every screen" point 3).

afterEach(cleanup);

describe('ListSkeleton', () => {
  it('shows nothing for a quick answer, then rows shaped like the table', async () => {
    const host = await render(<ListSkeleton rows={4} />);
    const status = document.querySelector('[role="status"]');
    expect(status?.getAttribute('aria-label')).toBe('Loading');
    expect(document.querySelectorAll('[data-testid="skeleton-row"]')).toHaveLength(0);
    await act(async () => {
      await new Promise((r) => setTimeout(r, 350));
    });
    expect(host.querySelectorAll('[data-testid="skeleton-row"]')).toHaveLength(4);
  });
});

describe('LoadError', () => {
  it('says what failed, and Try again asks again', async () => {
    const retry = vi.fn();
    const host = await render(<LoadError message="Could not load this folder." onRetry={retry} />);
    expect(host.querySelector('[role="alert"]')?.textContent).toContain('Could not load this folder.');
    await click(byName('button', 'Try again', host));
    expect(retry).toHaveBeenCalledTimes(1);
  });
});

describe('DriveEmpty', () => {
  it('heads with the first sentence and keeps the words whole for screen readers', async () => {
    const host = await render(<DriveEmpty words="Nothing here yet. Upload files or drop them here." actions={<button type="button">Upload</button>} />);
    const empty = host.querySelector('[data-testid="drive-empty"]')!;
    expect(empty.querySelector('h2')?.textContent).toBe('Nothing here yet.');
    expect(empty.textContent?.replace(/\s+/g, ' ').trim()).toBe('Nothing here yet. Upload files or drop them here.Upload');
    expect(byName('button', 'Upload', empty)).not.toBeNull();
  });

  it('is only its heading when it says one thing', async () => {
    const host = await render(<DriveEmpty words="This folder is empty." />);
    expect(host.querySelector('[data-testid="drive-empty"]')?.textContent).toBe('This folder is empty.');
  });
});
