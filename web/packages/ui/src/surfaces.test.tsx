// @vitest-environment happy-dom
import { act } from 'react';
import { createRoot } from 'react-dom/client';
import { afterEach, describe, expect, it } from 'vitest';
import { Card } from './card';
import { Dialog, DialogContent, DialogTitle } from './dialog';

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;

let host: HTMLElement | null = null;
let root: ReturnType<typeof createRoot> | null = null;

async function render(ui: React.ReactElement) {
  host = document.createElement('div');
  document.body.appendChild(host);
  root = createRoot(host);
  await act(async () => root!.render(ui));
}

afterEach(() => {
  act(() => root?.unmount());
  host?.remove();
});

describe('Card', () => {
  it('says it is a card, so a page and its tests find it whatever it looks like', async () => {
    await render(<Card>Inside</Card>);
    expect(host!.querySelector('[data-slot="card"]')?.textContent).toBe('Inside');
  });
});

describe('DialogContent', () => {
  it('grows into place only from the width of a small laptop up, so a phone sheet is where it belongs at once', async () => {
    await render(
      <Dialog open>
        <DialogContent>
          <DialogTitle>Share</DialogTitle>
        </DialogContent>
      </Dialog>
    );
    const classes = document.querySelector('[role="dialog"]')!.className.split(/\s+/);
    const zooms = classes.filter((c) => c.includes('zoom-'));
    expect(zooms.length).toBeGreaterThan(0);
    for (const zoom of zooms) expect(zoom.startsWith('sm:'), zoom).toBe(true);
  });
});
