// @vitest-environment happy-dom
import { beforeEach, describe, expect, it, vi } from 'vitest';

// The store reads what was remembered when it is made, so each test loads it afresh.
async function freshStore() {
  vi.resetModules();
  return (await import('./index')).useUIStore;
}

beforeEach(() => localStorage.clear());

describe('the sidebar', () => {
  it('starts open', async () => {
    expect((await freshStore()).getState().sidebarOpen).toBe(true);
  });

  it('remembers being collapsed to icons, across a reload', async () => {
    const first = await freshStore();
    first.getState().toggleSidebar();
    expect(first.getState().sidebarOpen).toBe(false);
    expect((await freshStore()).getState().sidebarOpen).toBe(false);
  });

  it('remembers being opened again', async () => {
    localStorage.setItem('teamup.sidebar', 'collapsed');
    const store = await freshStore();
    expect(store.getState().sidebarOpen).toBe(false);
    store.getState().setSidebarOpen(true);
    expect((await freshStore()).getState().sidebarOpen).toBe(true);
  });
});

describe('focus view', () => {
  it('is off to begin with, and toggles', async () => {
    const store = await freshStore();
    expect(store.getState().focusView).toBe(false);
    store.getState().toggleFocusView();
    expect(store.getState().focusView).toBe(true);
    store.getState().toggleFocusView();
    expect(store.getState().focusView).toBe(false);
  });

  it('is not remembered: a reload brings the sidebar back', async () => {
    (await freshStore()).getState().toggleFocusView();
    expect((await freshStore()).getState().focusView).toBe(false);
  });
});

describe('where the page starts, to the right of the sidebar', () => {
  it('follows the sidebar’s width, and is the whole screen in focus view', async () => {
    const { frameLeft } = await import('./index');
    expect(frameLeft({ sidebarOpen: true, focusView: false })).toBe('lg:left-[14.5rem]');
    expect(frameLeft({ sidebarOpen: false, focusView: false })).toBe('lg:left-16');
    expect(frameLeft({ sidebarOpen: true, focusView: true })).toBe('lg:left-0');
  });
});
