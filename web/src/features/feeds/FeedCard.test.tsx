// @vitest-environment happy-dom
import { afterEach, describe, expect, it } from 'vitest';
import { FeedCard } from './FeedCard';
import { byText, cleanup, click, render } from './testing';
import type { FeedCardData } from './types';

afterEach(cleanup);

const card: FeedCardData = {
  v: 1,
  kind: 'build',
  source: 'tekton',
  event: 'build.failed',
  status: 'failure',
  alert: true,
  title: 'build-and-push failed',
  project: 'billing-api',
  commit: 'a1b2c3d4e5f6',
  branch: 'main',
  durationSeconds: 130,
  pipeline: { name: 'build-and-push', run: 'run-7' },
  url: 'https://tekton.example.com/runs/7',
  occurredAt: '2026-12-24T14:30:00Z',
  changeKey: 'commit:a1b2c3d4e5f6',
};

describe('FeedCard', () => {
  it('carries what tests and styles find it by', async () => {
    const host = await render(<FeedCard card={card} />);
    const el = host.querySelector('[data-testid="feed-card"]')!;
    expect(el.getAttribute('data-kind')).toBe('build');
    expect(el.getAttribute('data-status')).toBe('failure');
    expect(el.getAttribute('data-event')).toBe('build.failed');
  });

  it('shows the project in bold, the title, the rows and the status', async () => {
    const host = await render(<FeedCard card={card} />);
    expect(host.querySelector('p strong, p .font-bold')?.textContent).toContain('billing-api');
    expect(host.textContent).toContain('build-and-push failed');
    expect(host.textContent).toContain('2m 10s');
    expect(host.textContent).toContain('a1b2c3d');
    expect(host.textContent).not.toContain('a1b2c3d4');
    expect(host.querySelector('[data-testid="feed-card-status"]')?.textContent).toBe('Failed');
  });

  it('opens its link in a new tab without handing over the opener', async () => {
    const host = await render(<FeedCard card={card} />);
    const link = host.querySelector('a')!;
    expect(link.getAttribute('href')).toBe('https://tekton.example.com/runs/7');
    expect(link.getAttribute('target')).toBe('_blank');
    expect(link.getAttribute('rel')).toBe('noopener noreferrer');
  });

  it('draws every value as text: nothing in a payload becomes markup', async () => {
    const hostile: FeedCardData = {
      ...card,
      title: '<img src=x onerror=alert(1)> **bold**',
      text: '<b>not bold</b>\n# not a heading\n[link](javascript:alert(1))',
      url: 'javascript:alert(1)',
    };
    const host = await render(<FeedCard card={hostile} />);
    expect(host.querySelector('img')).toBeNull();
    expect(host.querySelector('b')).toBeNull();
    expect(host.querySelector('strong')).toBeNull();
    expect(host.querySelector('h1')).toBeNull();
    expect(host.querySelector('a')).toBeNull();
    expect(host.textContent).toContain('<img src=x onerror=alert(1)> **bold**');
    expect(host.textContent).toContain('<b>not bold</b>');
  });

  it('cuts a long text to six lines with Show more, and gives the rest back', async () => {
    const long = Array.from({ length: 12 }, (_, i) => `line ${i + 1}`).join('\n');
    const host = await render(<FeedCard card={{ ...card, text: long }} />);
    const text = () => host.querySelector('[data-testid="feed-card-text"]')!;
    expect(text().className).toContain('line-clamp-6');
    await click(byText('button', 'Show more', host));
    expect(text().className).not.toContain('line-clamp-6');
    expect(host.textContent).toContain('Show less');
  });

  it('offers no Show more for a short text', async () => {
    const host = await render(<FeedCard card={{ ...card, text: 'short' }} />);
    expect(byText('button', 'Show more', host)).toBeNull();
  });

  it('says when it happened only if that is not about when it arrived', async () => {
    const near = await render(<FeedCard card={card} messageAt="2026-12-24T14:30:20Z" />);
    expect(near.textContent).not.toContain('Happened at');
    cleanup();
    const far = await render(<FeedCard card={card} messageAt="2026-12-24T16:30:20Z" />);
    expect(far.textContent).toContain('Happened at');
  });

  it('shows when it was posted in its own footer, since a card has no room for a time beside it', async () => {
    const at = '2026-12-24T14:30:20Z';
    const host = await render(<FeedCard card={{ ...card, url: undefined }} messageAt={at} />);
    const time = host.querySelector('[data-testid="feed-card-time"]');
    expect(time?.textContent).toBe(new Date(at).toLocaleTimeString(undefined, { hour: '2-digit', minute: '2-digit' }));
    expect(time?.getAttribute('datetime')).toBe(at);
    cleanup();
    const bare = await render(<FeedCard card={card} />);
    expect(bare.querySelector('[data-testid="feed-card-time"]')).toBeNull();
  });

  it('draws an unknown kind as a plain card', async () => {
    const host = await render(<FeedCard card={{ ...card, kind: 'pull' as never }} />);
    expect(host.textContent).not.toContain('Pipeline');
    expect(host.textContent).toContain('build-and-push failed');
  });
});
