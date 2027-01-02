// @vitest-environment happy-dom
import { renderToStaticMarkup } from 'react-dom/server';
import { describe, expect, it } from 'vitest';
import { RecMarkView } from './Recording';

// QA finding 1: in the corner window the REC mark took the room the call's name
// needs ("Rec..."). There it sits over the video's corner instead, taking none.

function mark(overlay: boolean) {
  const el = document.createElement('div');
  el.innerHTML = renderToStaticMarkup(<RecMarkView overlay={overlay} />);
  return el.querySelector('[data-testid="rec-mark"]') as HTMLElement;
}

describe('the REC mark', () => {
  it('sits over the video in a compact window, out of the title bar, and still says REC', () => {
    const root = mark(true);
    expect(root.textContent).toBe('REC');
    expect(root.getAttribute('title')).toBe('This call is being recorded');
    expect(root.className).toMatch(/\babsolute\b/);
    expect(root.className).toMatch(/left-1\/2/);
    expect(root.className).toMatch(/-translate-x-1\/2/);
    expect(root.className).toMatch(/\btop-2\b/);
    expect(root.className).toMatch(/pointer-events-none/);
    expect(root.className).toMatch(/bg-destructive\b/);
  });

  it('is in the title bar where there is room', () => {
    const root = mark(false);
    expect(root.textContent).toBe('REC');
    expect(root.className).not.toMatch(/\babsolute\b/);
    expect(root.className).toMatch(/bg-destructive\b/);
  });
});
