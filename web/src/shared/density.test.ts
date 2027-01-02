// @vitest-environment happy-dom
import { afterEach, describe, expect, it } from 'vitest';
import indexHtml from '../../index.html?raw';
import { applyDensity, savedDensity, setDensity } from './density';

afterEach(() => {
  localStorage.clear();
  delete document.documentElement.dataset.density;
});

describe('density', () => {
  it('is Comfortable for somebody who never chose', () => {
    expect(savedDensity('u1')).toBe('comfortable');
    applyDensity('u1');
    expect(document.documentElement.dataset.density).toBeUndefined();
  });

  it('puts Compact on the page and remembers it for that person only', () => {
    setDensity('u1', 'compact');
    expect(document.documentElement.dataset.density).toBe('compact');
    expect(savedDensity('u1')).toBe('compact');
    expect(savedDensity('u2')).toBe('comfortable');
  });

  it('applies the choice of whoever signs in, and back to Comfortable for somebody else', () => {
    setDensity('u1', 'compact');
    applyDensity('u2');
    expect(document.documentElement.dataset.density).toBeUndefined();
    applyDensity('u1');
    expect(document.documentElement.dataset.density).toBe('compact');
  });

  it('going back to Comfortable takes the attribute off', () => {
    setDensity('u1', 'compact');
    setDensity('u1', 'comfortable');
    expect(document.documentElement.dataset.density).toBeUndefined();
    expect(savedDensity('u1')).toBe('comfortable');
  });
});

/** Runs the inline script in index.html's <head>, which runs before the first paint. */
function runStartupScript(storage: Record<string, string>) {
  const match = indexHtml.match(/<head>[\s\S]*?<script>([\s\S]*?)<\/script>[\s\S]*?<\/head>/);
  expect(match).not.toBeNull();
  const dataset: Record<string, string> = {};
  const doc = {
    documentElement: { dataset, classList: { toggle: () => undefined }, style: { setProperty: () => undefined } },
  };
  const ls = { getItem: (k: string) => (k in storage ? storage[k] : null) };
  new Function('document', 'localStorage', 'matchMedia', match![1])(doc, ls, () => ({ matches: false }));
  return dataset;
}

describe('the startup script in index.html', () => {
  it('puts the last person’s Compact on the page before the first paint', () => {
    setDensity('u1', 'compact');
    const storage = Object.fromEntries(Object.keys(localStorage).map((k) => [k, localStorage.getItem(k)!]));
    expect(runStartupScript(storage).density).toBe('compact');
  });

  it('leaves the page Comfortable otherwise', () => {
    setDensity('u1', 'comfortable');
    const storage = Object.fromEntries(Object.keys(localStorage).map((k) => [k, localStorage.getItem(k)!]));
    expect(runStartupScript(storage).density).toBeUndefined();
    expect(runStartupScript({}).density).toBeUndefined();
  });
});
