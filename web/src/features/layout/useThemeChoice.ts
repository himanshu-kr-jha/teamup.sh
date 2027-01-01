import { useCallback, useState } from 'react';
import { applyTheme } from '@/shared/theme';

export type ThemeChoice = 'light' | 'dark' | 'system';

function saved(): ThemeChoice {
  try {
    const value = localStorage.getItem('theme');
    return value === 'light' || value === 'dark' ? value : 'system';
  } catch {
    return 'system';
  }
}

/** The theme somebody chose, Light, Dark or the same as their device, and a way to change it. */
export function useThemeChoice(): [ThemeChoice, (choice: ThemeChoice) => void] {
  const [choice, setChoice] = useState<ThemeChoice>(saved);
  const choose = useCallback((next: ThemeChoice) => {
    applyTheme(next);
    setChoice(next);
  }, []);
  return [choice, choose];
}
