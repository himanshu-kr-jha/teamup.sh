// @vitest-environment happy-dom
import { act } from 'react';
import { createRoot, type Root } from 'react-dom/client';
import { MemoryRouter, Route, Routes } from 'react-router-dom';
import { afterEach, describe, expect, it } from 'vitest';
import { NotFoundPage } from './NotFoundPage';

// Ticket 71: the 404 page says what happened and where to go.

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;

let root: Root | null = null;
let host: HTMLDivElement | null = null;

async function render(entries: string[]) {
  host = document.createElement('div');
  document.body.appendChild(host);
  root = createRoot(host);
  await act(async () =>
    root!.render(
      <MemoryRouter initialEntries={entries} initialIndex={entries.length - 1}>
        <Routes>
          <Route path="/chat" element={<p>Chat page</p>} />
          <Route path="*" element={<NotFoundPage />} />
        </Routes>
      </MemoryRouter>
    )
  );
}

afterEach(() => {
  act(() => root?.unmount());
  host?.remove();
});

describe('the page for an address the app does not have', () => {
  it('says what happened, naming the address', async () => {
    await render(['/no/such/page']);
    expect(host!.querySelector('h1')!.textContent).toBe('Page not found');
    expect(host!.textContent).toContain('/no/such/page');
    expect(host!.textContent).toMatch(/moved|mistyped/);
  });

  it('has one main way home, and a quieter way back', async () => {
    await render(['/chat', '/no/such/page']);
    const home = Array.from(host!.querySelectorAll('a')).find((a) => a.textContent === 'Go to TeamUp home')!;
    expect(home.getAttribute('href')).toBe('/chat');
    const back = Array.from(host!.querySelectorAll('button')).find((b) => b.textContent === 'Go back')!;
    await act(async () => back.click());
    expect(host!.textContent).toContain('Chat page');
  });

  it('offers no way back when there is nowhere to go back to', async () => {
    await render(['/no/such/page']);
    expect(Array.from(host!.querySelectorAll('button')).some((b) => b.textContent === 'Go back')).toBe(false);
  });
});
