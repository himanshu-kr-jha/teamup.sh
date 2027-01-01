// @vitest-environment happy-dom
import { act } from 'react';
import { createRoot, type Root } from 'react-dom/client';
import { afterEach, describe, expect, it, vi } from 'vitest';
import { CreateMenu } from './CreateMenu';

// The calendar's one main button (ticket 08): Create meeting, with the other
// things you can put on your own calendar, Block time and Add entry, behind
// the arrow beside it. On a phone it is a round + over the day.

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;

let root: Root | null = null;
let host: HTMLDivElement | null = null;

async function render(node: React.ReactNode) {
  host = document.createElement('div');
  document.body.appendChild(host);
  root = createRoot(host);
  await act(async () => root!.render(node));
}

afterEach(() => {
  act(() => root?.unmount());
  host?.remove();
  document.body.innerHTML = '';
});

const button = (name: string) =>
  Array.from(document.querySelectorAll<HTMLButtonElement>('button')).find(
    (b) => (b.getAttribute('aria-label') ?? b.textContent!.trim()) === name
  );
const items = () => Array.from(document.querySelectorAll('[role="menuitem"]')).map((el) => el.textContent!.trim());

async function openMenu(name: string) {
  const trigger = button(name)!;
  await act(async () => {
    trigger.dispatchEvent(new PointerEvent('pointerdown', { bubbles: true, button: 0, pointerType: 'mouse' }));
  });
  if (!document.querySelector('[role="menu"]')) {
    await act(async () => trigger.dispatchEvent(new KeyboardEvent('keydown', { key: 'Enter', bubbles: true })));
  }
}

describe('the Create button', () => {
  it('schedules a meeting', async () => {
    const onMeeting = vi.fn();
    await render(<CreateMenu onMeeting={onMeeting} onBlock={vi.fn()} onEntry={vi.fn()} />);
    await act(async () => button('Create meeting')!.click());
    expect(onMeeting).toHaveBeenCalledOnce();
  });

  it('keeps Block time and Add entry behind the arrow beside it', async () => {
    const onBlock = vi.fn();
    await render(<CreateMenu onMeeting={vi.fn()} onBlock={onBlock} onEntry={vi.fn()} />);
    expect(button('Block time')).toBeUndefined();
    await openMenu('More ways to create');
    expect(items()).toEqual(['Block time', 'Add entry']);
  });

  it('has no arrow on somebody else’s calendar, where only a meeting can be made', async () => {
    await render(<CreateMenu onMeeting={vi.fn()} />);
    expect(button('Create meeting')).toBeDefined();
    expect(button('More ways to create')).toBeUndefined();
  });

  it('is a round + on a phone, holding all three', async () => {
    await render(<CreateMenu variant="fab" onMeeting={vi.fn()} onBlock={vi.fn()} onEntry={vi.fn()} />);
    await openMenu('Create');
    expect(items()).toEqual(['Create meeting', 'Block time', 'Add entry']);
  });
});
