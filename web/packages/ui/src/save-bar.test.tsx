// @vitest-environment happy-dom
import { act } from 'react';
import { createRoot } from 'react-dom/client';
import { afterEach, describe, expect, it, vi } from 'vitest';
import { SaveBar } from './save-bar';

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;

let host: HTMLElement | null = null;
let root: ReturnType<typeof createRoot> | null = null;

async function render(ui: React.ReactElement) {
  host = document.createElement('div');
  document.body.appendChild(host);
  root = createRoot(host);
  await act(async () => root!.render(ui));
  return host;
}

const button = (name: string) =>
  Array.from(host!.querySelectorAll('button')).find((b) => b.textContent === name) ?? null;

afterEach(() => {
  act(() => root?.unmount());
  host?.remove();
});

describe('SaveBar', () => {
  it('shows nothing while nothing has changed', async () => {
    await render(<SaveBar dirty={false} onSave={vi.fn()} onDiscard={vi.fn()} />);
    expect(host!.querySelector('[role="region"]')).toBeNull();
  });

  it('says what is not saved and offers Discard and Save changes once something changed', async () => {
    await render(<SaveBar dirty changed={['Display name']} onSave={vi.fn()} onDiscard={vi.fn()} />);
    const bar = host!.querySelector('[role="region"]')!;
    expect(bar.getAttribute('aria-label')).toBe('Unsaved changes');
    expect(bar.textContent).toContain('Changes to Display name are not saved yet.');
    expect(button('Discard')).not.toBeNull();
    expect(button('Save changes')).not.toBeNull();
  });

  it('joins several changed things in plain words', async () => {
    await render(<SaveBar dirty changed={['Display name', 'Company role']} onSave={vi.fn()} onDiscard={vi.fn()} />);
    expect(host!.textContent).toContain('Changes to Display name and Company role are not saved yet.');
  });

  it('saves and discards when asked', async () => {
    const onSave = vi.fn();
    const onDiscard = vi.fn();
    await render(<SaveBar dirty onSave={onSave} onDiscard={onDiscard} />);
    expect(host!.textContent).toContain('You have changes that are not saved yet.');
    await act(async () => button('Save changes')!.click());
    await act(async () => button('Discard')!.click());
    expect(onSave).toHaveBeenCalledTimes(1);
    expect(onDiscard).toHaveBeenCalledTimes(1);
  });

  it('holds Save back with the reason when the change cannot be saved', async () => {
    await render(<SaveBar dirty blockedReason="Use at most 100 characters" onSave={vi.fn()} onDiscard={vi.fn()} />);
    expect(button('Save changes')!.disabled).toBe(true);
    expect(host!.textContent).toContain('Use at most 100 characters');
  });
});
