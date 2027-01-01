// @vitest-environment happy-dom
import { describe, expect, it } from 'vitest';
import { POPOUT_SIZE, dressLike, keepPopoutSize, popoutSupported, savedPopoutSize } from './popout';

function memoryStorage() {
  const data = new Map<string, string>();
  return {
    getItem: (k: string) => data.get(k) ?? null,
    setItem: (k: string, v: string) => void data.set(k, v),
  };
}

describe('popoutSupported', () => {
  it('is whether the browser has Document Picture-in-Picture', () => {
    expect(popoutSupported({} as Window)).toBe(false);
    expect(popoutSupported({ documentPictureInPicture: {} } as unknown as Window)).toBe(true);
  });
});

describe('the floating window size', () => {
  it('opens at the usual size the first time', () => {
    expect(savedPopoutSize(memoryStorage())).toEqual(POPOUT_SIZE);
  });

  it('opens at the size it was left at', () => {
    const storage = memoryStorage();
    keepPopoutSize({ width: 480.4, height: 300.6 }, storage);
    expect(savedPopoutSize(storage)).toEqual({ width: 480, height: 301 });
  });

  it('ignores a size too small to hold its buttons, or too big, or unreadable', () => {
    for (const raw of ['{"width":100,"height":80}', '{"width":5000,"height":4000}', 'not json', '{"width":"a"}']) {
      expect(savedPopoutSize({ getItem: () => raw })).toEqual(POPOUT_SIZE);
    }
  });

  it('survives storage that throws', () => {
    const throwing = {
      getItem: () => {
        throw new Error('blocked');
      },
      setItem: () => {
        throw new Error('blocked');
      },
    };
    expect(savedPopoutSize(throwing)).toEqual(POPOUT_SIZE);
    expect(() => keepPopoutSize({ width: 400, height: 300 }, throwing)).not.toThrow();
  });
});

describe('dressLike', () => {
  it('copies the styles, the theme and the company colours, and keeps them so', async () => {
    const style = document.createElement('style');
    style.textContent = '.tile { color: red; }';
    document.head.appendChild(style);
    document.documentElement.className = 'dark';
    document.documentElement.setAttribute('style', '--primary: 10 20% 30%;');

    const other = document.implementation.createHTMLDocument('floating');
    const stop = dressLike(document, other);
    expect(other.head.querySelector('style')?.textContent).toContain('.tile');
    expect(other.documentElement.className).toBe('dark');
    expect(other.documentElement.getAttribute('style')).toContain('--primary');

    // Switched to light while the window is open.
    document.documentElement.className = '';
    await new Promise((resolve) => setTimeout(resolve, 0));
    expect(other.documentElement.className).toBe('');

    stop();
    document.documentElement.className = 'dark';
    await new Promise((resolve) => setTimeout(resolve, 0));
    expect(other.documentElement.className).toBe('');
    document.documentElement.removeAttribute('style');
    document.documentElement.className = '';
    style.remove();
  });

  it('reads the addresses in the copied styles against the page, so its bundled fonts load in the window', () => {
    const other = document.implementation.createHTMLDocument('floating');
    dressLike(document, other)();
    const base = other.head.querySelector('base');
    expect(base).not.toBeNull();
    expect(base?.getAttribute('href')).toBe(document.baseURI);
    // Before any copied style, so every url() in them is read against it.
    expect(other.head.firstElementChild).toBe(base);
  });
});
