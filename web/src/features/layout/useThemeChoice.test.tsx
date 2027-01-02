// @vitest-environment happy-dom
import { act } from 'react';
import { createRoot, type Root } from 'react-dom/client';
import { afterEach, beforeEach, describe, expect, it } from 'vitest';
import { applyTheme } from '@/shared/theme';
import { useThemeChoice, type ThemeChoice } from './useThemeChoice';

// The account menu's theme, which Settings can change too while the menu's
// sidebar stays on screen: the menu must show what was chosen last, wherever.

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;

let root: Root | null = null;
let host: HTMLDivElement | null = null;
let seen: ThemeChoice | null = null;

function Probe() {
  const [choice] = useThemeChoice();
  seen = choice;
  return null;
}

beforeEach(() => {
  localStorage.clear();
  document.documentElement.classList.remove('dark');
});

afterEach(() => {
  act(() => root?.unmount());
  host?.remove();
});

describe('the theme choice', () => {
  it('follows a choice made elsewhere, such as in Settings, while it is on screen', async () => {
    host = document.createElement('div');
    document.body.appendChild(host);
    root = createRoot(host);
    await act(async () => root!.render(<Probe />));
    expect(seen).toBe('system');
    await act(async () => applyTheme('dark'));
    expect(seen).toBe('dark');
    // Light while the device is light changes nothing on screen, and is still followed.
    await act(async () => applyTheme('light'));
    expect(seen).toBe('light');
    await act(async () => applyTheme('system'));
    expect(seen).toBe('system');
  });
});
