import { act, type ReactNode } from 'react';
import { createRoot, type Root } from 'react-dom/client';
import { MemoryRouter } from 'react-router-dom';
import { QueryClient, QueryClientProvider } from '@tanstack/react-query';
import type { DriveItem } from './api';

// Shared by Drive's component tests: render into a real DOM, as the app does.
(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;

let root: Root | null = null;
let host: HTMLDivElement | null = null;

/** Pretends the screen is this wide, for the media queries the screens ask. */
export function screenWidth(px: number) {
  window.matchMedia = ((query: string) => {
    const min = /min-width:\s*(\d+)px/.exec(query);
    const max = /max-width:\s*(\d+)px/.exec(query);
    const matches = (!min || px >= Number(min[1])) && (!max || px <= Number(max[1])) && (!!min || !!max);
    return {
      matches,
      media: query,
      onchange: null,
      addEventListener: () => undefined,
      removeEventListener: () => undefined,
      addListener: () => undefined,
      removeListener: () => undefined,
      dispatchEvent: () => false,
    } as MediaQueryList;
  }) as typeof window.matchMedia;
}

export async function render(node: ReactNode, path = '/drive'): Promise<HTMLElement> {
  const client = new QueryClient({ defaultOptions: { queries: { retry: false, gcTime: 0 } } });
  host = document.createElement('div');
  document.body.appendChild(host);
  root = createRoot(host);
  await act(async () => {
    root!.render(
      <QueryClientProvider client={client}>
        <MemoryRouter initialEntries={[path]}>{node}</MemoryRouter>
      </QueryClientProvider>
    );
  });
  await settle();
  return host;
}

/** Lets pending promises, timers at 0 and state updates finish. */
export async function settle() {
  await act(async () => {
    await new Promise((r) => setTimeout(r, 0));
  });
}

export function cleanup() {
  act(() => root?.unmount());
  host?.remove();
  root = null;
  host = null;
  document.body.innerHTML = '';
}

export async function click(el: Element | null | undefined) {
  if (!el) throw new Error('nothing to click');
  await act(async () => {
    el.dispatchEvent(new MouseEvent('click', { bubbles: true, cancelable: true }));
  });
  await settle();
}

/** Opens a Radix menu the way a keyboard does: Enter on its trigger. */
export async function openMenu(trigger: Element | null | undefined) {
  if (!trigger) throw new Error('no menu trigger');
  await act(async () => {
    (trigger as HTMLElement).focus();
    trigger.dispatchEvent(new KeyboardEvent('keydown', { key: 'Enter', bubbles: true, cancelable: true }));
  });
  await settle();
}

/** The element with this accessible name, by its aria-label or its words. */
export function byName(role: string, name: string, scope: ParentNode = document): HTMLElement | null {
  const all = Array.from(scope.querySelectorAll<HTMLElement>(role === 'button' ? 'button,[role="button"]' : `[role="${role}"]`));
  return all.find((el) => (el.getAttribute('aria-label') ?? el.textContent ?? '').trim() === name) ?? null;
}

/** The words of every element of this role, in order. */
export function names(role: string, scope: ParentNode = document): string[] {
  return Array.from(scope.querySelectorAll<HTMLElement>(`[role="${role}"]`)).map((el) => (el.getAttribute('aria-label') ?? el.textContent ?? '').trim());
}

export const driveItem = (over: Partial<DriveItem> = {}): DriveItem => ({
  id: 'i1',
  kind: 'file',
  name: 'Release notes 2.14.pdf',
  parentId: 'f1',
  sizeBytes: 412 * 1024,
  contentType: 'application/pdf',
  ownerName: 'Mia Kapoor',
  updatedAt: new Date().toISOString(),
  updatedByName: 'Mia Kapoor',
  role: 'editor',
  shared: false,
  linkAccess: 'none',
  trashedAt: null,
  trashedByName: '',
  deletesOn: null,
  handedOverFromTeam: null,
  handedOverFrom: null,
  ...over,
});
