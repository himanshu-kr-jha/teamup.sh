// @vitest-environment happy-dom
import { act } from 'react';
import { afterEach, describe, expect, it, vi } from 'vitest';
import { ConversationList, type ConversationListProps } from './ConversationList';
import { byText, cleanup, click, render, settle } from '@/features/feeds/testing';

afterEach(cleanup);

const channel = (over: Record<string, unknown>) => ({
  id: 'c1',
  name: 'platform',
  type: 'public',
  unreadCount: 0,
  ...over,
});

async function list(over: Partial<ConversationListProps> = {}) {
  const props: ConversationListProps = {
    groups: [
      { label: 'Your own chat', heading: false, items: [channel({ id: 's1', name: 'Himanshu (you)', type: 'self' })] },
      {
        label: 'Channels',
        heading: true,
        items: [channel({ id: 'c1', name: 'platform' }), channel({ id: 'c2', name: 'release', unreadCount: 2 })],
      },
      {
        label: 'Direct messages',
        heading: true,
        items: [channel({ id: 'd1', name: 'Mia Kapoor', type: 'dm', counterpartId: 'u2', unreadCount: 14 })],
      },
    ],
    activeId: 'c1',
    loading: false,
    statusOf: () => 'available',
    personOf: () => undefined,
    onOpen: vi.fn(),
    onHide: vi.fn(),
    onNewChat: vi.fn(),
    onNewChannel: vi.fn(),
    ...over,
  };
  const host = await render(<ConversationList {...props} />);
  return { host, props };
}

async function openMenu(trigger: HTMLElement) {
  await act(async () => {
    trigger.focus();
    trigger.dispatchEvent(new KeyboardEvent('keydown', { key: 'Enter', bubbles: true, cancelable: true }));
  });
  await settle();
}

async function type(input: HTMLInputElement, value: string) {
  await act(async () => {
    const set = Object.getOwnPropertyDescriptor(HTMLInputElement.prototype, 'value')!.set!;
    set.call(input, value);
    input.dispatchEvent(new Event('input', { bubbles: true }));
  });
}

const row = (host: HTMLElement, id: string) => host.querySelector<HTMLElement>(`[data-conversation="${id}"]`)!;

describe('the conversation list', () => {
  it('is headed Chat, with Filter conversations and New conversation beside the heading', async () => {
    const { host, props } = await list();
    expect(host.querySelector('h1')?.textContent).toBe('Chat');
    const labels = Array.from(host.querySelector('h1')!.parentElement!.querySelectorAll('button')).map((b) => b.getAttribute('aria-label'));
    expect(labels).toEqual(['Filter conversations', 'New conversation']);
    await openMenu(host.querySelector('button[aria-label="New conversation"]')!);
    await click(byText('[role="menuitem"]', 'New chat'));
    expect(props.onNewChat).toHaveBeenCalled();
    await openMenu(host.querySelector('button[aria-label="New conversation"]')!);
    await click(byText('[role="menuitem"]', 'New channel'));
    expect(props.onNewChannel).toHaveBeenCalled();
  });

  it('filters the list by name as you type, and says when nothing matches', async () => {
    const { host } = await list();
    await click(host.querySelector('button[aria-label="Filter conversations"]'));
    const box = host.querySelector<HTMLInputElement>('input[aria-label="Filter conversations"]')!;
    expect(document.activeElement).toBe(box);
    await type(box, 'rel');
    expect(row(host, 'c2')).not.toBeNull();
    expect(host.querySelector('[data-conversation="c1"]')).toBeNull();
    expect(host.querySelector('[data-conversation="d1"]')).toBeNull();
    await type(box, 'zzz');
    expect(host.textContent).toContain('No conversations match');
  });

  it('closing the filter with Escape puts the focus back on its button, not on the page', async () => {
    const { host } = await list();
    const button = host.querySelector<HTMLButtonElement>('button[aria-label="Filter conversations"]')!;
    await click(button);
    const box = host.querySelector<HTMLInputElement>('input[aria-label="Filter conversations"]')!;
    await act(async () => {
      box.dispatchEvent(new KeyboardEvent('keydown', { key: 'Escape', bubbles: true, cancelable: true }));
    });
    await settle();
    expect(host.querySelector('input[aria-label="Filter conversations"]')).toBeNull();
    expect(document.activeElement).toBe(button);
  });

  it('Stop filtering also hands the focus back to the Filter button', async () => {
    const { host } = await list();
    const button = host.querySelector<HTMLButtonElement>('button[aria-label="Filter conversations"]')!;
    await click(button);
    await click(host.querySelector('button[aria-label="Stop filtering"]'));
    await settle();
    expect(document.activeElement).toBe(button);
  });

  it('gives its header buttons a finger-sized target on a phone', async () => {
    const { host } = await list();
    for (const label of ['Filter conversations', 'New conversation']) {
      expect(host.querySelector(`button[aria-label="${label}"]`)!.className).toContain('max-sm:size-11');
    }
  });

  it('keeps channels and people apart under their own headings, your own chat first with none', async () => {
    const { host } = await list();
    const groups = Array.from(host.querySelectorAll('[role="group"]'));
    expect(groups.map((g) => g.getAttribute('aria-label'))).toEqual(['Your own chat', 'Channels', 'Direct messages']);
    expect(groups[0].querySelector('h2')).toBeNull();
    expect(groups[1].querySelector('h2')?.textContent).toBe('Channels');
    expect(groups[2].querySelector('h2')?.textContent).toBe('Direct messages');
  });

  it('marks the open conversation as current, in the tint, not a solid fill', async () => {
    const { host } = await list();
    expect(row(host, 'c1').getAttribute('aria-current')).toBe('true');
    expect(row(host, 'c2').getAttribute('aria-current')).toBeNull();
    const wrap = row(host, 'c1').parentElement!;
    expect(wrap.className).toContain('bg-primary-subtle');
    expect(wrap.className).not.toMatch(/(^|\s)bg-primary(\s|$)/);
  });

  it('shows what is unread in bold with a count, said in words, and 9+ past nine', async () => {
    const { host } = await list();
    const release = row(host, 'c2');
    expect(release.querySelector('[data-unread-count]')?.getAttribute('aria-label')).toBe('2 unread');
    expect(release.querySelector('[data-name]')?.className).toContain('font-semibold');
    expect(row(host, 'd1').querySelector('[data-unread-count]')?.textContent).toBe('9+');
    expect(row(host, 'c1').querySelector('[data-unread-count]')).toBeNull();
  });

  it('shows unread mentions of you as a red count in place of the plain one', async () => {
    const { host } = await list({
      groups: [
        {
          label: 'Channels',
          heading: true,
          items: [channel({ id: 'c1', name: 'platform' }), channel({ id: 'c2', name: 'release', unreadCount: 5, mentionCount: 2 })],
        },
      ],
    });
    const release = row(host, 'c2');
    const badge = release.querySelector('[data-mention-count]');
    expect(badge?.textContent).toBe('2');
    expect(badge?.getAttribute('aria-label')).toBe('2 mentions of you');
    expect(badge?.className).toContain('bg-destructive');
    expect(release.querySelector('[data-unread-count]')).toBeNull();
  });

  it('shows no red count on the open conversation, which is being read', async () => {
    const { host } = await list({
      activeId: 'c2',
      groups: [{ label: 'Channels', heading: true, items: [channel({ id: 'c2', name: 'release', unreadCount: 1, mentionCount: 1 })] }],
    });
    expect(row(host, 'c2').querySelector('[data-mention-count]')).toBeNull();
  });

  it('opens a conversation when its row is pressed', async () => {
    const { host, props } = await list();
    await click(row(host, 'c2'));
    expect(props.onOpen).toHaveBeenCalledWith('c2');
  });

  it('offers Hide conversation on a person, not on a channel', async () => {
    const { host, props } = await list();
    expect(row(host, 'c1').parentElement!.querySelector('button[aria-label="Conversation actions"]')).toBeNull();
    const more = row(host, 'd1').parentElement!.querySelector<HTMLElement>('button[aria-label="Conversation actions"]')!;
    await act(async () => {
      more.focus();
      more.dispatchEvent(new KeyboardEvent('keydown', { key: 'Enter', bubbles: true, cancelable: true }));
    });
    await settle();
    await click(byText('[role="menuitem"]', 'Hide conversation'));
    expect(props.onHide).toHaveBeenCalledWith(expect.objectContaining({ id: 'd1' }));
  });

  it('while loading shows rows in the shape of the list, named for screen readers', async () => {
    const { host } = await list({ loading: true, groups: [] });
    expect(host.querySelector('[role="status"]')?.getAttribute('aria-label')).toBe('Loading conversations');
  });

  it('with nothing in it says what belongs here and offers to start a chat', async () => {
    const { host, props } = await list({ groups: [] });
    expect(host.textContent).toContain('No conversations yet');
    const start = byText('button', 'Start a chat', host);
    await click(start);
    expect(props.onNewChat).toHaveBeenCalled();
  });
});
