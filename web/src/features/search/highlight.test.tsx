import { renderToStaticMarkup } from 'react-dom/server';
import { describe, expect, it } from 'vitest';
import { renderHighlight } from './highlight';

const S = '\u0002';
const E = '\u0003';
const html = (snippet: string) => renderToStaticMarkup(<>{renderHighlight(snippet)}</>);

// A found message is a one- or two-line snippet: its formatting marks are
// left out, as in every other preview, and the match is still marked.
describe('renderHighlight', () => {
  it('marks the match', () => {
    expect(html(`the ${S}deploy${E} ran`)).toBe('<span>the </span><mark class="bg-yellow-200 text-inherit dark:bg-yellow-700">deploy</mark><span> ran</span>');
  });

  it('shows a formatted message as plain words', () => {
    const out = html(`*${S}deploy${E}* went out, see \`make ship\` and _notes_`);
    expect(out).not.toMatch(/[*_`]/);
    expect(out).toContain('>deploy</mark>');
    expect(out.replace(/<[^>]+>/g, '')).toBe('deploy went out, see make ship and notes');
  });

  it('keeps a lone star', () => {
    expect(html('5 * 3 is 15').replace(/<[^>]+>/g, '')).toBe('5 * 3 is 15');
  });
});
