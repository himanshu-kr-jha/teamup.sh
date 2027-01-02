// @vitest-environment happy-dom
import { afterEach, describe, expect, it } from 'vitest';
import { cleanup, click, render } from '../feeds/testing';
import { DensityChoice } from './DensityChoice';

const radio = (name: string) =>
  Array.from(document.querySelectorAll('[role="radio"]')).find((r) => r.textContent === name) as HTMLElement;

afterEach(() => {
  cleanup();
  localStorage.clear();
  delete document.documentElement.dataset.density;
});

describe('DensityChoice', () => {
  it('offers Comfortable and Compact, Comfortable chosen for somebody who never chose', async () => {
    await render(<DensityChoice userId="u1" />);
    expect(document.querySelector('[role="radiogroup"]')!.getAttribute('aria-label')).toBe('Density');
    expect(radio('Comfortable').getAttribute('aria-checked')).toBe('true');
    expect(radio('Compact').getAttribute('aria-checked')).toBe('false');
  });

  it('makes the whole app Compact at once, and remembers it for this person', async () => {
    await render(<DensityChoice userId="u1" />);
    await click(radio('Compact'));
    expect(document.documentElement.dataset.density).toBe('compact');
    expect(radio('Compact').getAttribute('aria-checked')).toBe('true');
    expect(localStorage.getItem('density:u1')).toBe('compact');
    await click(radio('Comfortable'));
    expect(document.documentElement.dataset.density).toBeUndefined();
  });
});

describe('DensityChoice before the person is known', () => {
  it('acts on a click at once, and keeps it for the person once they are known', async () => {
    const host = await render(<DensityChoice userId={undefined} />);
    await click(radio('Compact'));
    expect(document.documentElement.dataset.density).toBe('compact');
    expect(radio('Compact').getAttribute('aria-checked')).toBe('true');
    cleanup();
    void host;
    await render(<DensityChoice userId="u2" />);
    expect(localStorage.getItem('density:u2')).toBe('compact');
    expect(radio('Compact').getAttribute('aria-checked')).toBe('true');
  });
});
