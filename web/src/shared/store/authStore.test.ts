// @vitest-environment happy-dom
import { afterEach, describe, expect, it, vi } from 'vitest';

const someone = { id: 'u1', name: 'Ann', email: 'ann@example.com', roles: [], orgId: 'o' };

// A fresh copy of the store, made as a page load makes it, from what this
// browser has in local storage at that moment.
async function loadStore() {
  vi.resetModules();
  return (await import('./authStore')).useAuthStore;
}

afterEach(() => localStorage.clear());

describe('useAuthStore', () => {
  // The router's guard reads the store the moment the first page loads, so the
  // person remembered by this browser has to be there already, not a tick later.
  it('knows the remembered person as soon as it is made', async () => {
    localStorage.setItem('auth-storage', JSON.stringify({ state: { user: someone, isAuthenticated: true }, version: 0 }));
    const store = await loadStore();
    expect(store.getState().isAuthenticated).toBe(true);
    expect(store.getState().user?.name).toBe('Ann');
  });

  it('remembers who signs in, and forgets them on sign-out', async () => {
    const store = await loadStore();
    store.getState().setUser(someone);
    expect(JSON.parse(localStorage.getItem('auth-storage') ?? '{}').state).toEqual({ user: someone, isAuthenticated: true });
    store.getState().logout();
    expect(JSON.parse(localStorage.getItem('auth-storage') ?? '{}').state).toEqual({ user: null, isAuthenticated: false });
  });

  it('keeps only who is signed in, not the functions that change it', async () => {
    const store = await loadStore();
    store.getState().setUser(someone);
    expect(Object.keys(JSON.parse(localStorage.getItem('auth-storage') ?? '{}').state).sort()).toEqual(['isAuthenticated', 'user']);
  });
});
