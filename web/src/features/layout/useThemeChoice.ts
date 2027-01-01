import { useCallback, useSyncExternalStore } from 'react';
import { applyTheme, THEME_CHANGED } from '@/shared/theme';

export type ThemeChoice = 'light' | 'dark' | 'system';

function saved(): ThemeChoice {
  try {
    const value = localStorage.getItem('theme');
    return value === 'light' || value === 'dark' ? value : 'system';
  } catch {
    return 'system';
  }
}

/** A choice made here, in Settings, or in another tab. */
function subscribe(onChange: () => void) {
  window.addEventListener(THEME_CHANGED, onChange);
  window.addEventListener('storage', onChange);
  return () => {
    window.removeEventListener(THEME_CHANGED, onChange);
    window.removeEventListener('storage', onChange);
  };
}

/** The theme somebody chose, Light, Dark or the same as their device, and a way to change it. */
export function useThemeChoice(): [ThemeChoice, (choice: ThemeChoice) => void] {
  const choice = useSyncExternalStore(subscribe, saved);
  const choose = useCallback((next: ThemeChoice) => applyTheme(next), []);
  return [choice, choose];
}
