// @vitest-environment happy-dom
import { act } from 'react';
import { createRoot, type Root } from 'react-dom/client';
import { afterEach, beforeEach, describe, expect, it } from 'vitest';
import { ChangeLayoutDialog } from './ChangeLayoutDialog';
import { DEFAULT_LAYOUT, useCallLayout } from './callLayout';

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;

let root: Root | null = null;
beforeEach(() => useCallLayout.getState().set(DEFAULT_LAYOUT));
afterEach(() => {
  act(() => root?.unmount());
  root = null;
  document.body.innerHTML = '';
});

function open() {
  const host = document.createElement('div');
  document.body.appendChild(host);
  root = createRoot(host);
  act(() => root!.render(<ChangeLayoutDialog open onOpenChange={() => undefined} />));
  return document.body;
}

describe('Change layout (CallGrid board)', () => {
  it('offers the four layouts as radios, the number of tiles and the two choices', () => {
    const body = open();
    const dialog = body.querySelector('[role="dialog"]')!;
    expect(dialog.textContent).toContain('Change layout');
    const radios = [...dialog.querySelectorAll<HTMLInputElement>('input[type="radio"]')];
    expect(radios.map((r) => r.closest('label')!.querySelector('b')!.textContent)).toEqual(['Auto', 'Tiled', 'Spotlight', 'Sidebar']);
    expect(radios[0].checked).toBe(true);
    const range = dialog.querySelector<HTMLInputElement>('input[type="range"]')!;
    expect(range.getAttribute('aria-label')).toBe('Most tiles on screen');
    expect([range.min, range.max, range.value]).toEqual(['6', '49', '16']);
    expect(dialog.textContent).toContain('Hide tiles without video');
    expect(dialog.textContent).toContain('Show my own tile in the grid');
    expect(dialog.textContent).toContain('Only you see this change. Whoever speaks moves into view, so the grid never hides the talker.');
  });

  it('changes the layout as soon as you choose', () => {
    const body = open();
    const radios = body.querySelectorAll<HTMLInputElement>('input[type="radio"]');
    act(() => radios[1].click());
    expect(useCallLayout.getState().mode).toBe('tiled');
    const boxes = body.querySelectorAll<HTMLInputElement>('input[type="checkbox"]');
    act(() => boxes[0].click());
    act(() => boxes[1].click());
    expect(useCallLayout.getState().hideNoVideo).toBe(true);
    expect(useCallLayout.getState().showSelf).toBe(false);
  });
});
