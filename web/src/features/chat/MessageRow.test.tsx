// @vitest-environment happy-dom
import { act } from 'react';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { MessageBubble } from './MessageRow';
import { ForwardContext } from './ForwardDialog';
import { byText, cleanup, click, render, settle } from '@/features/feeds/testing';
import type { Message } from './types';

// A person's words are read with the mention list, which needs a signed-in
// session; what is being tested here is the row around them.
vi.mock('./MentionUI', async (importOriginal) => {
  const { createElement } = await import('react');
  return {
    ...(await importOriginal<typeof import('./MentionUI')>()),
    MessageText: ({ content }: { content: string }) => createElement('span', null, content),
  };
});

/** Pretends the window is a phone's, or not. */
function phone(on: boolean) {
  vi.spyOn(window, 'matchMedia').mockImplementation(
    (query: string) =>
      ({
        matches: on && query.includes('max-width'),
        media: query,
        addEventListener: () => {},
        removeEventListener: () => {},
        addListener: () => {},
        removeListener: () => {},
        onchange: null,
        dispatchEvent: () => false,
      }) as MediaQueryList
  );
}

beforeEach(() => phone(false));
afterEach(() => {
  cleanup();
  vi.restoreAllMocks();
});

const message = (over: Partial<Message> = {}): Message => ({
  id: 'm1',
  channelId: 'c1',
  userId: 'u2',
  userName: 'Mia Kapoor',
  content: 'Release 2.14 is on staging.',
  attachments: [],
  reactions: {},
  createdAt: new Date().toISOString(),
  ...over,
});

type Props = Partial<React.ComponentProps<typeof MessageBubble>>;

async function row(over: Props = {}) {
  const props: React.ComponentProps<typeof MessageBubble> = {
    message: message(),
    isOwn: false,
    status: 'available',
    grouped: false,
    currentUserId: 'u1',
    nameOf: () => undefined,
    onToggleReaction: vi.fn(),
    onPatch: vi.fn(),
    onOpenThread: vi.fn(),
    ...over,
  };
  const host = await render(
    <ForwardContext.Provider value={vi.fn()}>
      <MessageBubble {...props} />
    </ForwardContext.Provider>
  );
  return { host, props };
}

const rowOf = (host: HTMLElement) => host.querySelector<HTMLElement>('[data-message-id]')!;
const toolbar = (host: HTMLElement) => host.querySelector<HTMLElement>('[role="toolbar"][aria-label="Message actions"]');
const names = (el: Element | null) =>
  Array.from(el?.querySelectorAll('button') ?? []).map((b) => b.getAttribute('aria-label') ?? b.textContent?.trim());

async function key(el: Element, k: string) {
  await act(async () => {
    el.dispatchEvent(new KeyboardEvent('keydown', { key: k, bubbles: true, cancelable: true }));
  });
}

describe('a message in a channel', () => {
  it('sits on the left with the name and time above the words, your own too', async () => {
    const { host } = await row({ isOwn: true, message: message({ userId: 'u1', userName: 'Himanshu' }), layout: 'channel' });
    const r = rowOf(host);
    expect(r.dataset.layout).toBe('channel');
    expect(r.className).not.toContain('justify-end');
    expect(r.querySelector('[data-testid="message-author"]')?.textContent).toContain('Himanshu');
    expect(r.querySelector('time')?.getAttribute('datetime')).toBeTruthy();
    // No filled bubble behind the words in a channel.
    expect(r.querySelector('[data-testid="message"]')?.className).not.toContain('bg-primary');
  });

  it('in a run from the same person does not repeat the name', async () => {
    const { host } = await row({ grouped: true, layout: 'channel' });
    expect(host.querySelector('[data-testid="message-author"]')).toBeNull();
  });

  it('keeps its tools in one toolbar: react, reply in thread, forward, then more', async () => {
    const { host } = await row({ layout: 'channel' });
    expect(names(toolbar(host))).toEqual(['Add a reaction', 'Reply in thread', 'Forward', 'More actions']);
  });

  it('is one stop for Tab, and the arrow keys walk its tools', async () => {
    const { host } = await row({ layout: 'channel' });
    const tools = Array.from(toolbar(host)!.querySelectorAll('button'));
    expect(tools.map((t) => t.tabIndex)).toEqual([0, -1, -1, -1]);
    tools[0].focus();
    await key(tools[0], 'ArrowRight');
    expect(document.activeElement).toBe(tools[1]);
    await key(tools[1], 'End');
    expect(document.activeElement).toBe(tools[3]);
    await key(tools[3], 'ArrowRight');
    expect(document.activeElement).toBe(tools[0]);
    await key(tools[0], 'ArrowLeft');
    expect(document.activeElement).toBe(tools[3]);
    await key(tools[3], 'Home');
    expect(document.activeElement).toBe(tools[0]);
  });

  it('shows when its toolbar is in use from the keyboard, not only on hover', async () => {
    const { host } = await row({ layout: 'channel' });
    const bar = toolbar(host)!;
    expect(bar.className).toContain('group-hover:opacity-100');
    expect(bar.className).toContain('group-focus-within:opacity-100');
  });

  it('the reply tool opens the thread', async () => {
    const { host, props } = await row({ layout: 'channel' });
    await click(toolbar(host)!.querySelector('button[aria-label="Reply in thread"]'));
    expect(props.onOpenThread).toHaveBeenCalled();
  });

  it('in a read-only conversation has no reply tool', async () => {
    const { host } = await row({ layout: 'channel', readOnlyThread: true });
    expect(names(toolbar(host))).not.toContain('Reply in thread');
  });

  it('says how many replies and when the last one came, and opens the thread from there', async () => {
    const lastReplyAt = new Date(Date.now() - 5 * 60_000).toISOString();
    const { host, props } = await row({ layout: 'channel', message: message({ replyCount: 4, lastReplyAt }) });
    const link = byText('button', '4 replies', host)!;
    expect(link.textContent).toContain('Last reply');
    await click(link);
    expect(props.onOpenThread).toHaveBeenCalled();
  });

  it('marks a reaction you gave apart from the others, in words as well as colour', async () => {
    const { host } = await row({
      layout: 'channel',
      message: message({ reactions: { '👍': ['u1', 'u3'], '👀': ['u3'] } }),
    });
    const mine = host.querySelector('button[aria-pressed="true"]')!;
    const theirs = host.querySelector('button[aria-pressed="false"]')!;
    expect(mine.getAttribute('aria-label')).toContain('👍');
    expect(mine.className).toContain('bg-primary-subtle');
    expect(theirs.className).not.toContain('bg-primary-subtle');
  });
});

describe('a direct message', () => {
  it('is a bubble: yours on the right in the main colour, theirs on the left', async () => {
    const mine = await row({ isOwn: true, layout: 'bubble', message: message({ userId: 'u1' }) });
    expect(rowOf(mine.host).dataset.layout).toBe('bubble');
    expect(rowOf(mine.host).className).toContain('justify-end');
    expect(mine.host.querySelector('[data-testid="message"]')?.className).toContain('bg-primary');
    cleanup();
    const theirs = await row({ layout: 'bubble' });
    expect(rowOf(theirs.host).className).toContain('justify-start');
    expect(theirs.host.querySelector('[data-testid="message"]')?.className).toContain('bg-muted');
  });

  it("shows their time inside the bubble, so a phone that cannot point still sees when it came", async () => {
    const { host } = await row({ layout: 'bubble' });
    const inBubble = host.querySelector('[data-testid="message"] time');
    expect(inBubble?.getAttribute('datetime')).toBeTruthy();
  });

  it('on a touch screen keeps the time beside their bubble in sight rather than on hover', async () => {
    const { host } = await row({ layout: 'bubble' });
    const beside = Array.from(host.querySelectorAll('time')).find((t) => !t.closest('[data-testid="message"]'))!;
    const box = beside.closest('span.absolute')!;
    expect(box.className).toContain('coarse:opacity-100');
  });

  it('has the same toolbar as a channel message', async () => {
    const { host } = await row({ layout: 'bubble' });
    expect(names(toolbar(host))).toEqual(['Add a reaction', 'Reply in thread', 'Forward', 'More actions']);
  });
});

describe('on a phone', () => {
  beforeEach(() => phone(true));

  it('More actions opens a sheet from the bottom with the same actions as the menu', async () => {
    const selection = { active: false, selected: false, start: vi.fn(), toggle: vi.fn() };
    const { host } = await row({ layout: 'channel', selection });
    await click(host.querySelector('button[aria-label="More actions"]'));
    const sheet = document.querySelector('[role="dialog"]')!;
    expect(sheet).not.toBeNull();
    expect(document.querySelector('[role="menu"]')).toBeNull();
    const labels = Array.from(sheet.querySelectorAll('button')).map((b) => b.textContent?.trim());
    for (const label of ['Reply in thread', 'Forward', 'Select messages', 'Copy text', 'Who has read this']) {
      expect(labels).toContain(label);
    }
  });

  it('choosing an action in the sheet does it and closes the sheet', async () => {
    const { host, props } = await row({ layout: 'channel' });
    await click(host.querySelector('button[aria-label="More actions"]'));
    await click(byText('[role="dialog"] button', 'Reply in thread'));
    expect(props.onOpenThread).toHaveBeenCalled();
    await settle();
    expect(document.querySelector('[role="dialog"]')).toBeNull();
  });

  it('the sheet offers the quick reactions', async () => {
    const { host, props } = await row({ layout: 'channel' });
    await click(host.querySelector('button[aria-label="More actions"]'));
    await click(document.querySelector('[role="dialog"] button[aria-label="React with 👍"]'));
    expect(props.onToggleReaction).toHaveBeenCalledWith('m1', '👍', {});
  });

  it('your own message offers Edit and Delete for everyone while it can still change', async () => {
    const { host } = await row({ layout: 'bubble', isOwn: true, message: message({ userId: 'u1' }) });
    await click(host.querySelector('button[aria-label="More actions"]'));
    const labels = Array.from(document.querySelectorAll('[role="dialog"] button')).map((b) => b.textContent?.trim());
    expect(labels).toContain('Edit');
    expect(labels).toContain('Delete for everyone');
  });

  it('gives Tab to the actions button when the other tools are hidden on a touch screen', async () => {
    const style = document.createElement('style');
    style.textContent = '.coarse\\:hidden { display: none; }';
    document.head.appendChild(style);
    try {
      const { host } = await row({ layout: 'channel' });
      const actions = host.querySelector<HTMLButtonElement>('button[aria-label="More actions"]')!;
      expect(actions.tabIndex).toBe(0);
    } finally {
      style.remove();
    }
  });

  it('opens the sheet on a press and hold, as the board asks, and keeps its button only for the keyboard', async () => {
    const { host } = await row({ layout: 'channel' });
    const bar = toolbar(host)!;
    const tools = Array.from(bar.querySelectorAll('button'));
    expect(tools.slice(0, -1).every((t) => t.className.includes('coarse:hidden'))).toBe(true);
    // Out of sight on a touch screen until the keyboard reaches it.
    const more = tools[tools.length - 1];
    expect(more.className).toContain('coarse:opacity-0');
    expect(more.className).toContain('coarse:focus-visible:opacity-100');
    vi.useFakeTimers();
    try {
      await act(async () => {
        rowOf(host).parentElement!.dispatchEvent(new PointerEvent('pointerdown', { bubbles: true, pointerType: 'touch' }));
        vi.advanceTimersByTime(600);
      });
    } finally {
      vi.useRealTimers();
    }
    await settle();
    expect(document.querySelector('[role="dialog"]')).not.toBeNull();
  });
});

describe('the way into a thread', () => {
  it('on a phone says only how many, with an arrow, as the phone board does', async () => {
    phone(true);
    const lastReplyAt = new Date(Date.now() - 5 * 60_000).toISOString();
    const { host } = await row({ layout: 'channel', message: message({ replyCount: 4, lastReplyAt }) });
    const link = byText('button', '4 replies', host)!;
    expect(link.textContent).not.toContain('Last reply');
    expect(link.textContent).toContain('›');
  });

  it('shows the faces of up to three people who answered, as Main draws them', async () => {
    const repliers = [
      { id: 'u7', name: 'Mia Kapoor' },
      { id: 'u8', name: 'Pat Lee' },
      { id: 'u9', name: 'Sam Okafor' },
    ];
    const { host } = await row({ layout: 'channel', message: message({ replyCount: 4, repliers }) });
    const link = byText('button', '4 replies', host)!;
    const faces = link.querySelectorAll('[data-replier]');
    expect(faces.length).toBe(3);
    expect(faces[0].getAttribute('data-replier')).toBe('u7');
  });

  it('on a phone shows no faces, as the phone board does', async () => {
    phone(true);
    const { host } = await row({
      layout: 'channel',
      message: message({ replyCount: 1, repliers: [{ id: 'u7', name: 'Mia Kapoor' }] }),
    });
    expect(byText('button', '1 reply', host)!.querySelector('[data-replier]')).toBeNull();
  });

  it("says the last reply's time of day when it came today", async () => {
    const lastReplyAt = new Date();
    lastReplyAt.setHours(10, 41, 0, 0);
    const { host } = await row({ layout: 'channel', message: message({ replyCount: 4, lastReplyAt: lastReplyAt.toISOString() }) });
    const link = byText('button', '4 replies', host)!;
    const clock = lastReplyAt.toLocaleTimeString(undefined, { hour: '2-digit', minute: '2-digit' });
    expect(link.textContent).toContain(`Last reply ${clock}`);
  });
});

describe('a conversation between two people', () => {
  it('does not name the other person over each of their turns: the header already does', async () => {
    const { host } = await row({ layout: 'bubble', oneToOne: true });
    expect(host.querySelector('[data-testid="message-author"]')).toBeNull();
  });

  it('a group of several still names who said what', async () => {
    const { host } = await row({ layout: 'bubble' });
    expect(host.querySelector('[data-testid="message-author"]')?.textContent).toContain('Mia Kapoor');
  });
});

describe('on a touch tablet', () => {
  it('keeps More actions in sight: press and hold picks messages there, so the button is the way to the actions', async () => {
    const { host } = await row({ layout: 'channel' });
    const more = host.querySelector<HTMLButtonElement>('button[aria-label="More actions"]')!;
    expect(more.className).not.toContain('opacity-0');
  });
});

describe('the name over a channel message', () => {
  it('is in bold, as the board writes it', async () => {
    const { host } = await row({ layout: 'channel' });
    const name = host.querySelector('[data-testid="message-author"] > span')!;
    expect(name.className).toContain('font-bold');
  });
});

describe('the menu on a laptop', () => {
  it('says it is a menu and whether it is open, and keeps the toolbar in sight while it is', async () => {
    const { host } = await row({ layout: 'channel' });
    const trigger = host.querySelector<HTMLElement>('button[aria-label="More actions"]')!;
    expect(trigger.getAttribute('aria-haspopup')).toBe('menu');
    await act(async () => {
      trigger.focus();
      trigger.dispatchEvent(new KeyboardEvent('keydown', { key: 'Enter', bubbles: true, cancelable: true }));
    });
    await settle();
    expect(trigger.getAttribute('aria-expanded')).toBe('true');
    expect(toolbar(host)!.className).toContain('has-[[aria-expanded=true]]:opacity-100');
  });
});

describe('a reaction', () => {
  it('stays as it is while its change is on the way, with no spinner in place of the emoji', async () => {
    const { host } = await row({
      message: message({ reactions: { '👍': ['u3'] } }),
      onToggleReaction: vi.fn(() => new Promise<void>(() => {})),
    });
    const pill = Array.from(host.querySelectorAll('button')).find((b) => b.textContent?.includes('👍'))!;
    await act(async () => pill.click());
    expect(pill.getAttribute('aria-busy')).toBeNull();
    expect(pill.textContent).toContain('👍');
  });
});
