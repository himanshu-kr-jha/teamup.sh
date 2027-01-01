import type { Page } from '@playwright/test';

/**
 * The app's Ctrl shortcuts are Cmd ones on a Mac (src/shared/shortcuts/keys.ts),
 * so a spec presses `ControlOrMeta`, which Playwright turns into the key this
 * platform means, and reads what the buttons say through these.
 */

/** Whether the page thinks it is on a Mac, by the same test the app makes. */
export const onMac = (page: Page) =>
  page.evaluate(() => /mac|iphone|ipad|ipod/i.test(navigator.platform || navigator.userAgent));

/** How a tooltip names the modifier and Alt: "Ctrl" and "Alt", or "Cmd" and "Option" on a Mac. */
export async function keyNames(page: Page) {
  const mac = await onMac(page);
  return { mod: mac ? 'Cmd' : 'Ctrl', alt: mac ? 'Option' : 'Alt', ariaMod: mac ? 'Meta' : 'Control' };
}
