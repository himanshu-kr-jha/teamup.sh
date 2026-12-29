/**
 * A long description is folded after its first lines, with the rest a click
 * away and counted, so the conversation under it is not pushed a few screens
 * down. Lines are counted as written, blank ones left out: a short paragraph
 * per line reads the same as the board's preview of it.
 */

/** Lines shown while folded. */
export const FOLD_KEEP = 15;
/** Folded only when that hides more than a few lines; hiding three is not worth a click. */
export const FOLD_OVER = 18;

export interface DescriptionFold {
  folded: boolean;
  /** The Markdown to show while folded: the whole text when it is not. */
  shown: string;
  /** Written lines left out, for "Show more (N lines)". */
  hiddenLines: number;
}

const FENCE = /^\s*(```|~~~)/;

export function foldDescription(text: string, keep = FOLD_KEEP, over = FOLD_OVER): DescriptionFold {
  const all = text.split('\n');
  const written = all.filter((l) => l.trim() !== '').length;
  if (written <= over) return { folded: false, shown: text, hiddenLines: 0 };

  const shown: string[] = [];
  let count = 0;
  let inFence = false;
  for (const line of all) {
    if (count >= keep) break;
    shown.push(line);
    if (FENCE.test(line)) inFence = !inFence;
    if (line.trim() !== '') count++;
  }
  while (shown.length > 0 && shown[shown.length - 1].trim() === '') shown.pop();
  // Cut inside a code block, the rest of the page would read as code.
  if (inFence) shown.push('```');
  return { folded: true, shown: shown.join('\n'), hiddenLines: written - count };
}
