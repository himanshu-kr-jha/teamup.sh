// @vitest-environment happy-dom
import { act } from 'react';
import { createRoot, type Root } from 'react-dom/client';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';

// Collapsing the sidebar and focus view from the keyboard, and the way back
// out of focus view that is always on screen while it is on.

const bound = vi.hoisted(() => new Map<string, () => unknown>());
vi.mock('@/shared/shortcuts/ShortcutsProvider', () => ({
  useShortcut: (id: string, handler: () => unknown) => bound.set(id, handler),
}));
vi.mock('./useIsWide', () => ({ useIsWide: () => true }));
vi.mock('./useFrameCounts', () => ({ useFrameCounts: () => ({ chats: 2, tasks: 0, mail: 0, activity: 3 }) }));
vi.mock('@/shared/shortcuts/catalogue', async (real) => ({ ...(await real<object>()), shortcutText: (id: string) => (id === 'palette' ? 'Ctrl+K' : 'Ctrl+.') }));

import { FOCUS_NOTE_MS, FocusViewBar, FocusViewButtons, FrameKeys } from './FrameKeys';
import { useUIStore } from '@/shared/store';

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;

let root: Root | null = null;
let host: HTMLDivElement | null = null;

async function render(ui: React.ReactElement) {
  host = document.createElement('div');
  document.body.appendChild(host);
  root = createRoot(host);
  await act(async () => root!.render(ui));
}

beforeEach(() => {
  bound.clear();
  localStorage.clear();
  useUIStore.setState({ sidebarOpen: true, focusView: false, focusListShown: false });
});

afterEach(() => {
  act(() => root?.unmount());
  host?.remove();
});

describe('the frame’s keys', () => {
  it('collapse and open the sidebar with Ctrl+\\', async () => {
    await render(<FrameKeys />);
    act(() => void bound.get('view.sidebar')!());
    expect(useUIStore.getState().sidebarOpen).toBe(false);
    act(() => void bound.get('view.sidebar')!());
    expect(useUIStore.getState().sidebarOpen).toBe(true);
  });

  it('turn focus view on and off with Ctrl+.', async () => {
    await render(<FrameKeys />);
    act(() => void bound.get('view.focus')!());
    expect(useUIStore.getState().focusView).toBe(true);
    act(() => void bound.get('view.focus')!());
    expect(useUIStore.getState().focusView).toBe(false);
  });
});

describe('the way out of focus view', () => {
  it('is not there while the sidebar is', async () => {
    await render(<FocusViewBar />);
    expect(host!.textContent).toBe('');
  });

  it('says focus view is on, keeps Activity’s number in sight, and brings the sidebar back', async () => {
    useUIStore.setState({ focusView: true });
    await render(<FocusViewBar />);
    expect(host!.textContent).toContain('Focus view');
    const back = host!.querySelector<HTMLButtonElement>('button[aria-label^="Show the sidebar"]')!;
    expect(back.getAttribute('aria-label')).toContain('3 unread notifications');
    await act(async () => back.click());
    expect(useUIStore.getState().focusView).toBe(false);
  });

  it('steps out of the way after a few seconds, to a thin edge that brings it back on hover or focus', async () => {
    vi.useFakeTimers();
    try {
      useUIStore.setState({ focusView: true });
      await render(<FocusViewBar />);
      await act(async () => {
        vi.advanceTimersByTime(FOCUS_NOTE_MS + 10);
      });
      // Only the edge: the words are gone, the way back is still a real, named button.
      expect(host!.textContent).not.toContain('Focus view');
      const back = host!.querySelector<HTMLButtonElement>('button[aria-label^="Show the sidebar"]')!;
      expect(back).not.toBeNull();
      // Red, while something in Activity waits.
      expect(back.className).toContain('bg-destructive');
      await act(async () => back.focus());
      expect(host!.textContent).toContain('Focus view');
    } finally {
      vi.useRealTimers();
    }
  });
});

describe('the buttons a page’s header carries in focus view', () => {
  it('are not there outside focus view', async () => {
    await render(<FocusViewButtons />);
    expect(host!.querySelectorAll('button')).toHaveLength(0);
  });

  it('bring back the sidebar, with Activity’s number, and show the conversations, with the unread count', async () => {
    useUIStore.setState({ focusView: true });
    await render(<FocusViewButtons />);
    const sidebar = host!.querySelector<HTMLButtonElement>('button[aria-label="Show sidebar, 3 unread notifications"]')!;
    const list = host!.querySelector<HTMLButtonElement>('button[aria-label="Show conversations, 2 chats with unread messages"]')!;
    expect(sidebar.textContent).toContain('3');
    expect(list.textContent).toContain('2');
    await act(async () => list.click());
    expect(useUIStore.getState().focusListShown).toBe(true);
    expect(list.getAttribute('aria-pressed')).toBe('true');
    await act(async () => sidebar.click());
    expect(useUIStore.getState().focusView).toBe(false);
    // Leaving focus view forgets the list was asked for.
    expect(useUIStore.getState().focusListShown).toBe(false);
  });
});

describe('the note in focus view', () => {
  it('says Ctrl+K jumps to another conversation, as drawn', async () => {
    useUIStore.setState({ focusView: true });
    await render(<FocusViewBar />);
    expect(host!.textContent).toContain('Focus view · Ctrl+K to jump to another conversation');
  });
});
