/**
 * The call's own floating window: a Document Picture-in-Picture window, which
 * the browser keeps on top of every other tab and app. What is not React lives
 * here: whether the browser has one, how it is dressed like the page, and the
 * size somebody left it at.
 */

/** What Chromium offers; not yet in TypeScript's own description of the window. */
interface DocumentPictureInPicture extends EventTarget {
  requestWindow(options?: { width?: number; height?: number }): Promise<Window>;
  readonly window: Window | null;
}

declare global {
  interface Window {
    documentPictureInPicture?: DocumentPictureInPicture;
  }
}

export const POPOUT_SIZE = { width: 360, height: 270 };
const SIZE_KEY = 'teamup.callPopout.size';

/** Whether this browser can float the call over other tabs and apps (Chrome and Edge on a computer). */
export function popoutSupported(w: Window = window): boolean {
  return !!w.documentPictureInPicture;
}

/** The size somebody left the floating window at on this device, or the usual one. */
export function savedPopoutSize(storage: Pick<Storage, 'getItem'> | undefined = safeStorage()): { width: number; height: number } {
  try {
    const raw = storage?.getItem(SIZE_KEY);
    if (raw) {
      const { width, height } = JSON.parse(raw);
      // Never so small the buttons fall off, nor so big it covers what is being presented.
      if (Number.isFinite(width) && Number.isFinite(height) && width >= 200 && height >= 150 && width <= 1200 && height <= 900) {
        return { width: Math.round(width), height: Math.round(height) };
      }
    }
  } catch {
    // Unreadable: the usual size.
  }
  return { ...POPOUT_SIZE };
}

export function keepPopoutSize(size: { width: number; height: number }, storage: Pick<Storage, 'setItem'> | undefined = safeStorage()) {
  try {
    storage?.setItem(SIZE_KEY, JSON.stringify({ width: Math.round(size.width), height: Math.round(size.height) }));
  } catch {
    // Storage blocked: it opens at the usual size next time.
  }
}

function safeStorage(): Storage | undefined {
  try {
    return window.localStorage;
  } catch {
    return undefined;
  }
}

/**
 * Dresses a new document like this one: the same styles, and the same dark or
 * light and company colours on its root, kept so when they change. Returns what
 * stops the keeping.
 */
export function dressLike(from: Document, to: Document): () => void {
  // The copied styles keep their url()s as written, such as the bundled fonts'
  // /assets/...: read against the page's own address, not the new window's blank one.
  const base = to.createElement('base');
  base.setAttribute('href', from.baseURI);
  to.head.prepend(base);
  for (const sheet of Array.from(from.styleSheets)) {
    try {
      const style = to.createElement('style');
      style.textContent = Array.from(sheet.cssRules, (rule) => rule.cssText).join('\n');
      to.head.appendChild(style);
    } catch {
      // A sheet from another origin cannot be read; it is linked instead.
      if (!sheet.href) continue;
      const link = to.createElement('link');
      link.rel = 'stylesheet';
      link.href = sheet.href;
      to.head.appendChild(link);
    }
  }
  const copyRoot = () => {
    to.documentElement.className = from.documentElement.className;
    const style = from.documentElement.getAttribute('style');
    if (style) to.documentElement.setAttribute('style', style);
    else to.documentElement.removeAttribute('style');
  };
  copyRoot();
  const View = from.defaultView?.MutationObserver ?? MutationObserver;
  const observer = new View(copyRoot);
  observer.observe(from.documentElement, { attributes: true, attributeFilter: ['class', 'style'] });
  return () => observer.disconnect();
}
