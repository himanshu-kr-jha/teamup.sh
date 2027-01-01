import { describe, expect, it } from 'vitest';
import {
  CARD_EXCERPT_MAX,
  cardExcerpt,
  messageText,
  parseMailCard,
  sourceOf,
  taskDescription,
  taskFormDescription,
  taskTitle,
} from './mailLinks';
import { parseBlocks, plainText, toHtml } from '@/shared/richText/format';

// TeamUp Mail stage 6, mail and the rest of TeamUp
// (.scratch/mail/spec.md section 6; .scratch/mail/stage-6-test-contract.md).

describe('the excerpt of a shared card', () => {
  it('keeps a short text whole, with its lines folded into spaces', () => {
    expect(cardExcerpt('Hello,\n\nthe  plan is ready.')).toBe('Hello, the plan is ready.');
  });

  it('cuts a long text at a word boundary and says so, in at most 300 characters', () => {
    const text = Array.from({ length: 200 }, (_, i) => `word${i}`).join(' ');
    const out = cardExcerpt(text);
    expect(out.length).toBeLessThanOrEqual(CARD_EXCERPT_MAX + 3);
    expect(out.endsWith('...')).toBe(true);
    // No half word before the dots.
    const last = out.slice(0, -3).split(' ').pop() ?? '';
    expect(text.split(' ')).toContain(last);
  });

  it('leaves exactly 300 characters alone', () => {
    const text = 'a'.repeat(300);
    expect(cardExcerpt(text)).toBe(text);
  });

  it('cuts one very long word where it must', () => {
    const out = cardExcerpt('x'.repeat(500));
    expect(out).toBe('x'.repeat(CARD_EXCERPT_MAX) + '...');
  });

  it('lets a stop the cut ends on give way to the dots', () => {
    const out = cardExcerpt('Done. '.repeat(60));
    expect(out.endsWith('Done...')).toBe(true);
    expect(out.endsWith('....')).toBe(false);
  });

  it('never ends on the space before the dots', () => {
    const out = cardExcerpt('a '.repeat(200));
    expect(out.endsWith(' ...')).toBe(false);
  });
});

describe('the text of a message', () => {
  it('prefers the plain text', () => {
    expect(messageText({ text: 'Plain', html: '<p>Html</p>' })).toBe('Plain');
  });

  it('falls back to the html with its tags taken out and its paragraphs kept', () => {
    expect(messageText({ html: '<p>One</p><p>Two &amp; three</p><style>p{}</style>' })).toBe('One\n\nTwo & three');
  });

  it('is empty for a message with neither', () => {
    expect(messageText({})).toBe('');
  });
});

describe('a task made from a mail', () => {
  const base = {
    subject: 'Quarterly plan',
    from: { name: 'Asha Rao', address: 'asha@example.com' },
    date: '2026-12-22T10:30:00Z',
    text: 'Please review the plan.',
  };

  it('is titled by the subject, or says there was none', () => {
    expect(taskTitle('Quarterly plan')).toBe('Quarterly plan');
    expect(taskTitle('  ')).toBe('(no subject)');
    expect(taskTitle('x'.repeat(600))).toHaveLength(500);
  });

  it('starts with who sent it and when, then the message', () => {
    const d = taskDescription(base);
    const [first, blank, ...rest] = d.split('\n');
    expect(first).toMatch(/^From mail: Quarterly plan, sent by Asha Rao asha@example\.com on \d{1,2} December 2026 at \d{2}:\d{2}( \S+)?$/);
    expect(blank).toBe('');
    expect(rest.join('\n')).toBe('Please review the plan.');
  });

  it('gives the address alone when the sender had no name', () => {
    const d = taskDescription({ ...base, from: { address: 'asha@example.com' } });
    expect(d.split('\n')[0]).toContain('sent by asha@example.com on');
  });

  it('is only its first line for a mail with no text', () => {
    expect(taskDescription({ ...base, text: '  ' }).includes('\n')).toBe(false);
  });

  it('keeps the message below the first line, cut at the size a description can hold', () => {
    const d = taskDescription({ ...base, text: 'y'.repeat(20000) });
    expect(d.length).toBeLessThanOrEqual(10000);
  });

  // A task's description is Markdown; a mail is plain text, and shows as the sender wrote it.
  it("fills the form with the mail's text escaped, so Markdown shows it as it is", () => {
    const text = [
      '# Not a heading',
      '> not a quote',
      '- not a list',
      '* nor this',
      '1. nor a numbered item',
      '---',
      'a | b',
      '--|--',
      'Keep **these** stars, _these_ lines, ~~this~~ and `this`, and [this](https://example.com/x) as they are.',
      '```',
      'not code',
      '```',
      'See https://example.com/a_b about snake_case.',
    ].join('\n');
    const description = taskFormDescription({ text });
    const html = toHtml(parseBlocks(description, 'markdown'));
    for (const tag of ['<h', '<blockquote', '<ul', '<ol', '<li', '<table', '<pre', '<strong', '<em', '<del', '<code']) {
      expect(html).not.toContain(tag);
    }
    expect(html).not.toContain('>this</a>');
    // The address alone still links.
    expect(html).toContain('href="https://example.com/a_b"');
    // And the words are the sender's, every character of them.
    expect(plainText(description, 'markdown')).toBe(text);
  });
});

describe("a task's source", () => {
  it('opens for somebody who can, and says so for everybody else', () => {
    expect(sourceOf({ subject: 'Plan', canOpen: true, mailboxId: 'b1', threadId: 't1', folder: 'archive' })).toEqual({
      line: 'From mail: Plan',
      href: '/mail/b1/archive/t1',
    });
    expect(sourceOf({ subject: 'Plan', canOpen: false })).toEqual({ line: 'From a mail you cannot open', href: null });
  });

  it('looks in the Inbox when the server does not say where the mail is', () => {
    expect(sourceOf({ subject: 'Plan', canOpen: true, mailboxId: 'b1', threadId: 't1' })?.href).toBe('/mail/b1/inbox/t1');
  });

  it('is nothing for a task made some other way', () => {
    expect(sourceOf(undefined)).toBeNull();
    expect(sourceOf(null)).toBeNull();
  });

  it('cannot open what it has no address for', () => {
    expect(sourceOf({ subject: 'Plan', canOpen: true })?.href).toBeNull();
  });
});

describe('a mail card in a chat', () => {
  const card = { from: 'Asha Rao', subject: 'Plan', date: '2026-12-22T10:30:00Z', excerpt: 'Hello' };

  it('reads from the message content', () => {
    expect(parseMailCard(JSON.stringify(card))).toEqual(card);
  });

  it('reads from an object too', () => {
    expect(parseMailCard(card)).toEqual(card);
  });

  it('is nothing for anything else, so the bubble falls back to plain text', () => {
    expect(parseMailCard('not json')).toBeNull();
    expect(parseMailCard('{"subject":1}')).toBeNull();
    expect(parseMailCard(undefined)).toBeNull();
  });

  it('tolerates a missing excerpt', () => {
    expect(parseMailCard({ from: 'A', subject: 'S', date: '2026-12-22T10:30:00Z' })?.excerpt).toBe('');
  });
});
