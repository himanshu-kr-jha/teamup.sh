import type { Page } from '@playwright/test';

export interface LayoutReport {
  /** Wrong on any screen: the page scrolls sideways, something runs off it, a dialog or menu does not fit. */
  problems: string[];
  /** For a person to judge: text cut off with an ellipsis, small tap targets on a phone. */
  notes: string[];
}

/**
 * The cheap layout checks every screenshot also has to pass.
 *
 * Only a container that scrolls sideways itself (a table, a row of tabs, code)
 * may hold something wider than the screen. Something clipped by an ancestor's
 * overflow: hidden is still cut off, so that is not an excuse. Things wholly off
 * the screen (a drawer slid away) are not drawn and are not counted.
 */
export async function layoutProblems(page: Page, options: { phone?: boolean } = {}): Promise<LayoutReport> {
  // Measured at rest: a sheet still sliding up from the bottom is below the screen for that moment.
  await page.evaluate(() =>
    Promise.all(document.getAnimations().filter((a) => a.effect?.getTiming().iterations !== Infinity).map((a) => a.finished.catch(() => undefined)))
  );
  return page.evaluate(({ phone }) => {
    const problems: string[] = [];
    const notes: string[] = [];
    const root = document.documentElement;
    const vw = root.clientWidth;
    const vh = window.innerHeight;
    const name = (el: Element) => {
      const label = el.getAttribute('aria-label') || (el.textContent ?? '').trim().replace(/\s+/g, ' ');
      return `<${el.tagName.toLowerCase()}> "${label.slice(0, 40)}"`;
    };
    // Overflow on one axis makes the other scroll too, so a dialog that only meant to
    // scroll down also scrolls sideways once something in it is too wide. Only a
    // container that says so in its classes (or a table, or code) is meant to.
    const meantToScrollSideways = (el: Element) =>
      el.tagName === 'PRE' || el.tagName === 'TABLE' || el.hasAttribute('data-scroll-x') ||
      /(^|\s)overflow-x-(auto|scroll)(\s|$)|(^|\s)overflow-(auto|scroll)(\s|$)/.test(typeof el.className === 'string' ? el.className : '');
    const insideSidewaysScroller = (el: Element) => {
      for (let p = el.parentElement; p && p !== document.body; p = p.parentElement) if (meantToScrollSideways(p)) return true;
      return false;
    };
    // Clipped to nothing on purpose (sr-only) or not drawn at all.
    const invisible = (el: Element) => {
      const style = getComputedStyle(el);
      if (style.visibility === 'hidden' || style.display === 'none' || Number(style.opacity) === 0) return true;
      for (let p: Element | null = el; p && p !== document.body; p = p.parentElement) {
        const s = getComputedStyle(p);
        if (s.clip === 'rect(0px, 0px, 0px, 0px)' || s.clipPath === 'inset(50%)' || Number(s.opacity) === 0) return true;
      }
      return false;
    };

    if (root.scrollWidth > vw + 1) problems.push(`page scrolls sideways: ${root.scrollWidth}px of content in a ${vw}px window`);
    if (document.body.scrollWidth > vw + 1) problems.push(`body scrolls sideways: ${document.body.scrollWidth}px in ${vw}px`);

    const reported: Element[] = [];
    for (const el of Array.from(document.body.querySelectorAll<HTMLElement>('*'))) {
      if (el.closest('svg') && el.tagName.toLowerCase() !== 'svg') continue;
      // A loading bar slides across the top on purpose.
      if (el.closest('[role="progressbar"]')) continue;
      const rect = el.getBoundingClientRect();
      if (rect.width < 2 || rect.height < 2) continue;
      // Wholly off the screen is not drawn; partly off is cut off.
      if (rect.left >= vw || rect.right <= 0 || rect.top >= vh || rect.bottom <= 0) continue;
      const offRight = rect.right > vw + 1;
      const offLeft = rect.left < -1;
      const style = getComputedStyle(el);
      if (/auto|scroll/.test(style.overflowX) && el.scrollWidth > el.clientWidth + 1 && !meantToScrollSideways(el) && !insideSidewaysScroller(el) && !invisible(el)) {
        problems.push(`${name(el)} scrolls sideways (${el.scrollWidth}px in ${el.clientWidth}px)`);
      }
      if (!offRight && !offLeft) {
        if (el.children.length === 0 && el.textContent?.trim() && el.scrollWidth > el.clientWidth + 1 && /hidden|clip/.test(style.overflowX) && el.clientWidth > 1) {
          notes.push(`clipped text "${el.textContent.trim().slice(0, 50)}" (${el.scrollWidth}px in ${el.clientWidth}px)`);
        }
        continue;
      }
      if (insideSidewaysScroller(el) || invisible(el)) continue;
      // Only the outermost thing that runs off: everything inside it does too.
      if (reported.some((r) => r.contains(el))) continue;
      reported.push(el);
      problems.push(`${name(el)} runs off the ${offRight ? 'right' : 'left'} edge (${Math.round(rect.left)}..${Math.round(rect.right)}px of ${vw}px)`);
    }

    // A heading or paragraph squeezed to a sliver, one broken word per line, as a
    // task's title once was beside two fixed-width pickers on a tablet.
    for (const el of Array.from(document.querySelectorAll<HTMLElement>('main h1, main h2, main h3, main p, [role="dialog"] h2, [role="dialog"] p'))) {
      if (invisible(el) || el.closest('table, [role="table"], [role="grid"]')) continue;
      const text = (el.textContent ?? '').trim();
      const rect = el.getBoundingClientRect();
      if (text.length > 40 && rect.width > 0 && rect.width < 120 && getComputedStyle(el).whiteSpace !== 'nowrap') {
        problems.push(`${name(el)} is squeezed to ${Math.round(rect.width)}px wide`);
      }
    }

    // A dialog or a menu that does not fit cannot be read or used in full.
    for (const el of Array.from(document.querySelectorAll<HTMLElement>('[role="dialog"], [role="alertdialog"], [role="menu"], [data-radix-popper-content-wrapper] > *'))) {
      if (invisible(el)) continue;
      const rect = el.getBoundingClientRect();
      if (rect.width < 2 || rect.height < 2) continue;
      if (rect.top < -1 || rect.bottom > vh + 1 || rect.left < -1 || rect.right > vw + 1) {
        problems.push(`${el.getAttribute('role') ?? 'popover'} ${name(el)} does not fit the window (${Math.round(rect.left)},${Math.round(rect.top)} to ${Math.round(rect.right)},${Math.round(rect.bottom)} in ${vw}x${vh})`);
      }
    }

    if (phone) {
      // About 40px is what a thumb can hit reliably. Text links inside a sentence are exempt.
      const targets = document.querySelectorAll<HTMLElement>('button, a[href], [role="button"], [role="tab"], [role="menuitem"], [role="option"], input:not([type="hidden"]), select, [role="checkbox"], [role="switch"]');
      for (const el of Array.from(targets)) {
        if (invisible(el)) continue;
        const rect = el.getBoundingClientRect();
        if (rect.width < 2 || rect.height < 2 || rect.bottom <= 0 || rect.top >= vh || rect.right <= 0 || rect.left >= vw) continue;
        if (el.tagName === 'A' && getComputedStyle(el).display === 'inline') continue;
        if (Math.min(rect.width, rect.height) < 32) notes.push(`small tap target ${name(el)} ${Math.round(rect.width)}x${Math.round(rect.height)}`);
      }
    }
    return { problems: [...new Set(problems)], notes: [...new Set(notes)] };
  }, { phone: !!options.phone });
}
