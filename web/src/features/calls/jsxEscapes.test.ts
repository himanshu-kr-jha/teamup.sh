import { describe, expect, it } from 'vitest';

// JSX text is not a JavaScript string: "\u00b7" written between tags reaches the
// screen as the six characters, not as a middle dot. Only inside {'...'} or a
// template literal does the escape turn into the character.

// Every component's source, as text.
const sources = import.meta.glob<string>('/src/**/*.tsx', { query: '?raw', import: 'default', eager: true });

/** Lines where an escape sits in JSX text: after a tag or a closing brace, outside quotes. */
function escapesInJsxText(source: string): string[] {
  return source
    .split('\n')
    .filter((line) => /(^|>|\})[^<>{}`'"]*\\u[0-9a-fA-F]{4}[^{}`'"]*(<|\{|$)/.test(line))
    .filter((line) => !line.trim().startsWith('//') && !line.trim().startsWith('*'));
}

describe('JSX text', () => {
  it('writes a character itself, never a \\u escape that would show as letters', () => {
    expect(Object.keys(sources).length).toBeGreaterThan(100);
    const found = Object.entries(sources).flatMap(([file, source]) => escapesInJsxText(source).map((line) => `${file}: ${line.trim()}`));
    expect(found).toEqual([]);
  });
});
