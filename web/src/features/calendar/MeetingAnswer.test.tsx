// @vitest-environment happy-dom
import { act } from 'react';
import { createRoot, type Root } from 'react-dom/client';
import { QueryClient, QueryClientProvider } from '@tanstack/react-query';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';

const respond = vi.fn();
vi.mock('@/shared/api/client', () => ({ meetingsApi: { respond: (...a: unknown[]) => respond(...a) } }));
vi.mock('@teamup/ui/use-toast', () => ({ useToast: () => ({ error: vi.fn(), success: vi.fn(), toast: vi.fn() }) }));

import { MeetingAnswerButtons } from './MeetingAnswer';

// Yes / Maybe / No to a TeamUp meeting (2 January 2027): the answer is sent,
// the chosen one is marked, and pressing it again takes it back.

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;

let root: Root | null = null;
let host: HTMLDivElement | null = null;

async function render(node: React.ReactNode) {
  host = document.createElement('div');
  document.body.appendChild(host);
  root = createRoot(host);
  await act(async () => root!.render(<QueryClientProvider client={new QueryClient()}>{node}</QueryClientProvider>));
}

const button = (name: string) => Array.from(document.querySelectorAll<HTMLButtonElement>('button')).find((b) => b.textContent!.trim() === name)!;

beforeEach(() => respond.mockReset());
afterEach(() => {
  act(() => root?.unmount());
  host?.remove();
});

describe('answering a meeting', () => {
  it('sends the answer and hands back the counts', async () => {
    respond.mockResolvedValue({ data: { answer: 'maybe', going: { yes: 2, maybe: 1, no: 0 } } });
    const onAnswered = vi.fn();
    await render(<MeetingAnswerButtons callId="c1" onAnswered={onAnswered} />);
    expect(['Yes', 'Maybe', 'No'].map((n) => button(n).getAttribute('aria-pressed'))).toEqual(['false', 'false', 'false']);
    await act(async () => button('Maybe').click());
    expect(respond).toHaveBeenCalledWith('c1', 'maybe');
    expect(onAnswered).toHaveBeenCalledWith('maybe', { yes: 2, maybe: 1, no: 0 });
  });

  it('takes the answer back when the chosen one is pressed again', async () => {
    respond.mockResolvedValue({ data: { answer: '', going: { yes: 1, maybe: 0, no: 0 } } });
    const onAnswered = vi.fn();
    await render(<MeetingAnswerButtons callId="c1" answer="yes" onAnswered={onAnswered} />);
    expect(button('Yes').getAttribute('aria-pressed')).toBe('true');
    await act(async () => button('Yes').click());
    expect(respond).toHaveBeenCalledWith('c1', '');
    expect(onAnswered).toHaveBeenCalledWith(undefined, { yes: 1, maybe: 0, no: 0 });
  });
});
