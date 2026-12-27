// @vitest-environment happy-dom
import { act } from 'react';
import { createRoot } from 'react-dom/client';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { useDebounced } from './useDebounced';

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;

beforeEach(() => vi.useFakeTimers());
afterEach(() => vi.useRealTimers());

describe('useDebounced', () => {
  it('takes a value once it has stopped changing, so typing asks the server once', () => {
    const seen: string[] = [];
    function Probe({ value }: { value: string }) {
      seen.push(useDebounced(value, 250));
      return null;
    }
    const host = document.createElement('div');
    const root = createRoot(host);
    act(() => root.render(<Probe value="" />));
    act(() => root.render(<Probe value="l" />));
    act(() => vi.advanceTimersByTime(100));
    act(() => root.render(<Probe value="lo" />));
    act(() => vi.advanceTimersByTime(249));
    expect(seen[seen.length - 1]).toBe('');
    act(() => vi.advanceTimersByTime(1));
    expect(seen[seen.length - 1]).toBe('lo');
    expect(seen).not.toContain('l');
    act(() => root.unmount());
  });
});
