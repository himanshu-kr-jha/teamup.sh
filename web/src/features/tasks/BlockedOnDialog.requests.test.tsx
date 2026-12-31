// @vitest-environment happy-dom
import { act } from 'react';
import { createRoot, type Root } from 'react-dom/client';
import { QueryClient, QueryClientProvider } from '@tanstack/react-query';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';

// What the blocked-on picker asks of the server to choose the task a task waits
// for. It used to load the board, a page of every status's tasks, each time the
// dialog opened and at every pause in typing; it now asks the light task search
// the top bar uses, and only for words worth asking about.

const api = vi.hoisted(() => ({ find: vi.fn(), list: vi.fn(), board: vi.fn() }));

vi.mock('@/shared/api/client', () => ({
  orgApi: { listUsers: () => Promise.resolve({ data: [{ id: 'u1', name: 'Mia Manager', email: 'mia@x.test' }] }) },
  tasksApi: { find: api.find, list: api.list, board: api.board },
}));

import { BlockedOnDialog } from './BlockedOnDialog';

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;

let root: Root | null = null;
let host: HTMLDivElement | null = null;
let asked: { q: string; signal?: AbortSignal }[] = [];

const HITS = [
  { id: 'self', key: 'TEA-1', title: 'Integrate the vendor API', status: 'in_progress' },
  { id: 'open', key: 'TEA-2', title: 'Vendor contract signed', status: 'todo' },
  { id: 'done', key: 'TEA-3', title: 'Vendor shortlist', status: 'done' },
];

beforeEach(() => {
  vi.useFakeTimers();
  asked = [];
  api.find.mockImplementation((params: { q: string }, opts?: { signal?: AbortSignal }) => {
    asked.push({ q: params.q, signal: opts?.signal });
    return new Promise((resolve) => setTimeout(() => resolve({ data: HITS }), 100));
  });
  api.list.mockResolvedValue({ data: HITS });
  api.board.mockResolvedValue({ data: {} });
});

afterEach(() => {
  act(() => root?.unmount());
  host?.remove();
  root = null;
  host = null;
  vi.useRealTimers();
});

async function wait(ms: number) {
  for (let left = ms; left >= 0; left -= 25) {
    await act(async () => {
      await vi.advanceTimersByTimeAsync(Math.min(25, left));
    });
  }
}

async function mount() {
  const client = new QueryClient({ defaultOptions: { queries: { retry: false } } });
  host = document.createElement('div');
  document.body.appendChild(host);
  root = createRoot(host);
  await act(async () => {
    root!.render(
      <QueryClientProvider client={client}>
        <BlockedOnDialog open onOpenChange={() => undefined} taskId="self" taskTitle="Integrate the vendor API" onSave={async () => undefined} />
      </QueryClientProvider>
    );
  });
  await wait(10);
}

/** Opens the task picker and answers its search box. */
async function openTaskPicker() {
  const trigger = document.getElementById('blockedTask')!;
  await act(async () => {
    trigger.dispatchEvent(new PointerEvent('pointerdown', { bubbles: true, button: 0 }));
    trigger.click();
  });
  await wait(10);
  return document.querySelector<HTMLInputElement>('input[aria-label="Search tasks"]')!;
}

async function key(input: HTMLInputElement, value: string) {
  await act(async () => {
    const set = Object.getOwnPropertyDescriptor(HTMLInputElement.prototype, 'value')!.set!;
    set.call(input, value);
    input.dispatchEvent(new Event('input', { bubbles: true }));
  });
}

async function type(input: HTMLInputElement, word: string, gap = 150) {
  for (let i = input.value.length + 1; i <= word.length; i++) {
    await key(input, word.slice(0, i));
    await wait(gap);
  }
}

const options = () => Array.from(document.querySelectorAll('[role="option"]')).map((o) => o.textContent);
const status = () => Array.from(document.querySelectorAll('[role="status"]')).map((s) => s.textContent);

describe('the blocked-on task picker', () => {
  it('never loads the board, opened or searched', async () => {
    await mount();
    const input = await openTaskPicker();
    expect(input, 'the search box').toBeTruthy();
    await type(input, 'vendor');
    await wait(2000);
    expect(api.list).not.toHaveBeenCalled();
    expect(api.board).not.toHaveBeenCalled();
    expect(asked.map((a) => a.q)).toEqual(['vendor']);
  });

  it('before three letters asks nothing and says how to find a task', async () => {
    await mount();
    const input = await openTaskPicker();
    await wait(1000);
    expect(asked).toEqual([]);
    expect(options()).toEqual(['No task']);
    expect(status().join(' ')).toContain('Type 3 letters or more');
    await type(input, 've');
    await wait(1000);
    expect(asked).toEqual([]);
  });

  it('offers what the server found, without the task itself or finished work', async () => {
    await mount();
    const input = await openTaskPicker();
    await type(input, 'vendor');
    await wait(1000);
    expect(options()).toEqual(['TEA-2 Vendor contract signed']);
  });

  it('cancels the search for a prefix once the words change', async () => {
    api.find.mockImplementation((params: { q: string }, opts?: { signal?: AbortSignal }) => {
      asked.push({ q: params.q, signal: opts?.signal });
      return new Promise((resolve) => setTimeout(() => resolve({ data: HITS }), 1500));
    });
    await mount();
    const input = await openTaskPicker();
    await type(input, 'ven');
    await wait(300);
    const prefix = asked.filter((a) => a.q === 'ven');
    expect(prefix).toHaveLength(1);
    await key(input, 'vend');
    await wait(2000);
    expect(prefix[0].signal?.aborted).toBe(true);
  });
});
