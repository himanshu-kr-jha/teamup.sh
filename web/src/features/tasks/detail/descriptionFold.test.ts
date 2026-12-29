import { describe, expect, it } from 'vitest';
import { foldDescription } from './descriptionFold';

const lines = (n: number, prefix = 'Line') => Array.from({ length: n }, (_, i) => `${prefix} ${i + 1}`).join('\n');

describe('folding a long description', () => {
  it('leaves a short one whole', () => {
    expect(foldDescription(lines(10))).toEqual({ folded: false, shown: lines(10), hiddenLines: 0 });
  });

  it('does not fold to hide only a few lines', () => {
    expect(foldDescription(lines(18)).folded).toBe(false);
  });

  it('shows the first 15 lines and counts the rest', () => {
    const fold = foldDescription(lines(40));
    expect(fold.folded).toBe(true);
    expect(fold.shown).toBe(lines(15));
    expect(fold.hiddenLines).toBe(25);
  });

  it('counts written lines, not the blank ones between paragraphs', () => {
    const text = Array.from({ length: 20 }, (_, i) => `Paragraph ${i + 1}`).join('\n\n');
    const fold = foldDescription(text);
    expect(fold.folded).toBe(true);
    expect(fold.shown.split('\n').filter((l) => l.trim()).length).toBe(15);
    expect(fold.shown.endsWith('Paragraph 15')).toBe(true);
    expect(fold.hiddenLines).toBe(5);
  });

  it('closes a code block it cuts through, so the rest of the page is not code', () => {
    const text = ['Intro', '```', ...Array.from({ length: 30 }, (_, i) => `code ${i}`), '```', 'After'].join('\n');
    const fold = foldDescription(text);
    expect(fold.folded).toBe(true);
    expect(fold.shown.split('\n').slice(-1)[0]).toBe('```');
    expect(fold.shown.split('\n').filter((l) => l.trim() === '```')).toHaveLength(2);
  });
});
