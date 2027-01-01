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

const row = (host: HTMLElement, id: string) => host.querySelector<HTMLElement>(`[data-conversation="${id}"]`)!;

describe('the conversation list', () => {
  it('is headed Chat, with New chat and New channel beside the heading', async () => {
    const { host, props } = await list();
    expect(host.querySelector('h1')?.textContent).toBe('Chat');
    await click(host.querySelector('button[aria-label="New chat"]'));
    expect(props.onNewChat).toHaveBeenCalled();
    await click(host.querySelector('button[aria-label="New channel"]'));
    expect(props.onNewChannel).toHaveBeenCalled();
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
