// @vitest-environment happy-dom
import { act } from 'react';
import { afterEach, describe, expect, it, vi } from 'vitest';
import { MessageBubble } from './ChatPage';
import { cleanup, render, settle } from '@/features/feeds/testing';
import type { FeedCardData } from '@/features/feeds/types';

// A person's words are read with the mention list, which needs a signed-in
// session; what is being tested here is the bubble around them.
vi.mock('@/features/saved/useSaved', () => ({ useSaveToggle: () => ({ saved: false, toggle: () => Promise.resolve() }) }));
vi.mock('./MentionUI', async (importOriginal) => {
  const { createElement } = await import('react');
  return {
    ...(await importOriginal<typeof import('./MentionUI')>()),
    MessageText: ({ content }: { content: string }) => createElement('span', null, content),
  };
});

afterEach(cleanup);

const NIL = '00000000-0000-0000-0000-000000000000';

const card: FeedCardData = {
  v: 1,
  kind: 'deploy',
  source: 'simple',
  event: 'deploy.failed',
  status: 'failure',
  alert: true,
  title: 'Deploy failed 1.4.2',
  project: 'billing-api',
  version: '1.4.2',
  previous: '1.4.1',
  environment: 'production',
  occurredAt: new Date().toISOString(),
  changeKey: '',
};

const botMessage = (over: Record<string, unknown> = {}) => ({
  id: 'm1',
  channelId: 'c1',
  userId: NIL,
  userName: 'Deploys',
  content: 'billing-api: Deploy failed 1.4.2 **not bold**',
  attachments: [],
  reactions: {},
  createdAt: new Date().toISOString(),
  kind: 'bot',
  bot: { name: 'Deploys', feedId: 'f1' },
  card,
  ...over,
});

async function bubble(message: ReturnType<typeof botMessage>, canDeleteBot = false, readOnlyThread = false) {
  return render(
    <MessageBubble
      message={message}
      readOnlyThread={readOnlyThread}
      isOwn={false}
      status="offline"
      grouped={false}
      currentUserId="u1"
      nameOf={() => undefined}
      onToggleReaction={vi.fn()}
      onPatch={vi.fn()}
      onOpenThread={vi.fn()}
      canDeleteBot={canDeleteBot}
    />
  );
}

async function openMenu(host: HTMLElement) {
  const trigger = host.querySelector<HTMLElement>('button[aria-label="More actions"]')!;
  await act(async () => {
    trigger.focus();
    trigger.dispatchEvent(new KeyboardEvent('keydown', { key: 'Enter', bubbles: true, cancelable: true }));
  });
  await settle();
  return Array.from(document.querySelectorAll('[role="menuitem"]')).map((e) => e.textContent?.trim());
}

describe('a bot message', () => {
  it('is a card from the feed, named, with a Bot badge and no picture of a person', async () => {
    const host = await bubble(botMessage());
    expect(host.querySelector('[data-testid="feed-card"]')?.getAttribute('data-event')).toBe('deploy.failed');
    expect(host.textContent).toContain('Deploys');
    expect(host.textContent).toContain('Bot');
    expect(host.querySelector('[data-testid="bot-avatar"]')).not.toBeNull();
    expect(host.querySelector('img')).toBeNull();
  });

  it('draws the card, not its summary text as Markdown', async () => {
    const host = await bubble(botMessage());
    expect(host.textContent).not.toContain('**not bold**');
    expect(host.querySelector('strong')).toBeNull();
  });

  it('with no card falls back to its plain content', async () => {
    const host = await bubble(botMessage({ card: undefined, content: 'plain words' }));
    expect(host.querySelector('[data-testid="feed-card"]')).toBeNull();
    expect(host.textContent).toContain('plain words');
  });

  it('cannot be edited, and is not deletable by an ordinary member; reply stays', async () => {
    const host = await bubble(botMessage(), false);
    const items = await openMenu(host);
    expect(items.some((t) => t?.includes('Reply in thread'))).toBe(true);
    expect(items.some((t) => t?.includes('Edit'))).toBe(false);
    expect(items.some((t) => t?.includes('Delete'))).toBe(false);
  });

  it('is deletable by whoever administers the conversation, and still not editable', async () => {
    const host = await bubble(botMessage(), true);
    const items = await openMenu(host);
    expect(items.some((t) => t?.includes('Delete for everyone'))).toBe(true);
    expect(items.some((t) => t?.includes('Edit'))).toBe(false);
  });

  it('a feed whose name is gone still shows its name', async () => {
    const host = await bubble(botMessage({ bot: { name: 'Deploys', feedId: null } }));
    expect(host.textContent).toContain('Deploys');
  });

  it('in a feed’s own conversation opens its change’s thread to read, and offers no reply', async () => {
    const host = await bubble(botMessage({ replyCount: 3 }), false, true);
    const link = Array.from(host.querySelectorAll('button')).find((b) => b.textContent?.includes('3 replies'));
    expect(link).toBeTruthy();
    const items = await openMenu(host);
    expect(items.some((t) => t?.includes('Reply in thread'))).toBe(false);
  });
});
