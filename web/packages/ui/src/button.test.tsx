// @vitest-environment happy-dom
import { act } from 'react';
import { createRoot } from 'react-dom/client';
import { afterEach, describe, expect, it, vi } from 'vitest';
import { Button, IconButton } from './button';

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;

let host: HTMLElement | null = null;
let root: ReturnType<typeof createRoot> | null = null;

async function render(ui: React.ReactElement) {
  host = document.createElement('div');
  document.body.appendChild(host);
  root = createRoot(host);
  await act(async () => root!.render(ui));
  return host.querySelector('button')!;
}

afterEach(() => {
  act(() => root?.unmount());
  host?.remove();
});

describe('Button', () => {
  it('is busy while its click is working, and a second press does nothing', async () => {
    let finish!: () => void;
    const onClick = vi.fn(() => new Promise<void>((resolve) => (finish = resolve)));
    const button = await render(<Button onClick={onClick}>Save</Button>);

    await act(async () => button.click());
    expect(button.getAttribute('aria-busy')).toBe('true');
    await act(async () => button.click());
    expect(onClick).toHaveBeenCalledTimes(1);

    await act(async () => finish());
    expect(button.hasAttribute('aria-busy')).toBe(false);
    await act(async () => button.click());
    expect(onClick).toHaveBeenCalledTimes(2);
  });

  it('keeps its words while busy, so it keeps its width', async () => {
    const button = await render(<Button busy>Send invite</Button>);
    expect(button.textContent).toContain('Send invite');
    expect(button.getAttribute('aria-disabled')).toBe('true');
  });

  it('stays focusable while busy, so the keyboard does not lose its place', async () => {
    const button = await render(<Button busy>Save</Button>);
    expect(button.disabled).toBe(false);
  });

  it('comes out of busy when the work fails', async () => {
    let fail!: (e: Error) => void;
    const button = await render(
      <Button onClick={() => new Promise<void>((_, reject) => (fail = reject)).catch(() => undefined)}>Save</Button>
    );
    await act(async () => button.click());
    expect(button.getAttribute('aria-busy')).toBe('true');
    await act(async () => fail(new Error('offline')));
    expect(button.hasAttribute('aria-busy')).toBe(false);
  });
});

describe('IconButton', () => {
  it('says what it does to screen readers and on hover', async () => {
    const button = await render(
      <IconButton label="Search">
        <svg />
      </IconButton>
    );
    expect(button.getAttribute('aria-label')).toBe('Search');
    expect(button.getAttribute('title')).toBe('Search');
  });
});
