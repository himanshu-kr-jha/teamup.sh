import { type ClassValue, clsx } from 'clsx';
import { extendTailwindMerge } from 'tailwind-merge';

/**
 * tailwind-merge knows Tailwind's own class names, not TeamUp's: told nothing,
 * it takes `text-caption` for a colour and drops it when `text-primary` follows.
 * These are the names the preset adds (kept in step by cn.test.ts).
 */
const merge = extendTailwindMerge({
  extend: {
    classGroups: {
      'font-size': [{ text: ['tiny', 'caption', 'small', 'body', 'large', 'section', 'page', 'title'] }],
      shadow: [{ shadow: ['raised', 'menu', 'dialog'] }],
    },
  },
});

/** Class names joined, a later one winning over an earlier one that sets the same thing. */
export function cn(...inputs: ClassValue[]) {
  return merge(clsx(inputs));
}
