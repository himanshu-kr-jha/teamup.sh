import { useSyncExternalStore } from 'react';

/**
 * Whether a saved choice means dark. Nothing saved means the same as System.
 *
 * The inline script in index.html applies this same rule before the first paint,
 * where it cannot import anything. theme.test.ts keeps the two in step.
 */
export function isDarkTheme(saved: string | null, systemDark: boolean): boolean {
  return saved === 'dark' || (saved !== 'light' && systemDark);
}

/** Saves a choice of 'light', 'dark' or 'system' and puts it on screen. */
export function applyTheme(choice: string) {
  localStorage.setItem('theme', choice);
  const systemDark = window.matchMedia('(prefers-color-scheme: dark)').matches;
  document.documentElement.classList.toggle('dark', isDarkTheme(choice, systemDark));
  // Whatever shows the choice (the account menu, Settings) follows it, even when the screen stays the same.
  window.dispatchEvent(new Event(THEME_CHANGED));
}

/** Fired on window whenever a theme is chosen. */
export const THEME_CHANGED = 'teamup:theme';

function subscribeToDocumentClass(onChange: () => void) {
  const observer = new MutationObserver(onChange);
  observer.observe(document.documentElement, { attributes: true, attributeFilter: ['class'] });
  return () => observer.disconnect();
}

/** The theme actually on screen, whoever set it. */
export function useIsDark(): boolean {
  return useSyncExternalStore(subscribeToDocumentClass, () => document.documentElement.classList.contains('dark'));
}
