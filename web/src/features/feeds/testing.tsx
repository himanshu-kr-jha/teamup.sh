import { act, type ReactNode } from 'react';
import { createRoot, type Root } from 'react-dom/client';
import { QueryClient, QueryClientProvider } from '@tanstack/react-query';
import type { Feed, FeedDestination, FeedTarget } from './types';

// Shared by the feeds component tests: render into a real DOM, as the app does.
(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;

let root: Root | null = null;
let host: HTMLDivElement | null = null;

export async function render(node: ReactNode): Promise<HTMLElement> {
  const client = new QueryClient({ defaultOptions: { queries: { retry: false, gcTime: 0 } } });
  host = document.createElement('div');
  document.body.appendChild(host);
  root = createRoot(host);
  await act(async () => {
    root!.render(<QueryClientProvider client={client}>{node}</QueryClientProvider>);
  });
  await settle();
  return host;
}

/** Lets pending promises and state updates finish. */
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

export async function click(el: Element | null) {
  if (!el) throw new Error('nothing to click');
  await act(async () => {
    el.dispatchEvent(new MouseEvent('click', { bubbles: true, cancelable: true }));
  });
  await settle();
}

export const byText = (selector: string, text: string, scope: ParentNode = document) =>
  Array.from(scope.querySelectorAll(selector)).find((el) => el.textContent?.includes(text)) ?? null;

/** A destination as the server lists it, which the asker may remove. */
export function destinationOf(t: FeedTarget, over: Partial<FeedDestination> = {}): FeedDestination {
  return {
    id: `d-${t.id}`,
    type: t.type,
    targetId: t.id,
    name: t.name,
    hidden: false,
    filters: { failuresOnly: false, environments: [], branches: [], projects: [] },
    gone: '',
    noAccess: false,
    canRemove: true,
    createdBy: null,
    createdAt: '2026-12-20T10:00:00Z',
    ...over,
  };
}

/** A test's feed with the destinations its one destination implies, unless it names them. */
export function withDestinations(f: Omit<Feed, 'destinations' | 'canManage'> & Partial<Feed>, over: Partial<Feed>): Feed {
  return {
    ...f,
    destinations: over.destinations ?? [destinationOf(f.destination)],
    canManage: over.canManage ?? true,
  } as Feed;
}
