import { useEffect, useState, type ReactNode } from 'react';
import { TabsList } from './tabs';
import { cn } from './cn';
import { hiddenSides } from './hidden-sides';

/** Which ends of the strip are hiding tabs, kept up to date as it scrolls or resizes. */
function useHiddenSides(strip: HTMLElement | null) {
  const [sides, setSides] = useState({ left: false, right: false });
  useEffect(() => {
    if (!strip) return;
    const update = () => {
      const next = hiddenSides(strip.scrollLeft, strip.clientWidth, strip.scrollWidth);
      setSides((now) => (now.left === next.left && now.right === next.right ? now : next));
    };
    update();
    strip.addEventListener('scroll', update, { passive: true });
    // The strip for its own width, the tabs for theirs once the web font arrives.
    const observer = new ResizeObserver(update);
    [strip, ...Array.from(strip.children)].forEach((el) => observer.observe(el));
    const mutations = new MutationObserver(update);
    mutations.observe(strip, { childList: true });
    return () => {
      strip.removeEventListener('scroll', update);
      observer.disconnect();
      mutations.disconnect();
    };
  }, [strip]);
  return sides;
}

/**
 * Where to scroll a strip so the chosen tab shows, with the strip's left edge
 * always on a tab's edge. Centring it left a clipped scrap of the tab before
 * ("m" of Overview) at the left of a phone's strip, which read as a stray
 * letter. So the tab before it shows whole if both fit, else the chosen one
 * starts the strip; a strip already showing it whole is left where it is.
 */
export function tabScrollLeft(strip: HTMLElement, active: HTMLElement): number {
  const pad = parseFloat(getComputedStyle(strip).paddingLeft) || 0;
  const now = strip.scrollLeft;
  // Where a tab sits in the strip's own scrolled content. Not offsetLeft: the
  // strip is not the tabs' offset parent, so offsetLeft moves as it scrolls,
  // and a strip already scrolled was sent to the wrong place.
  const origin = strip.getBoundingClientRect().left + strip.clientLeft - now;
  const box = (el: Element) => {
    const r = el.getBoundingClientRect();
    return { left: r.left - origin, right: r.right - origin };
  };
  const { left: start, right: end } = box(active);
  if (start - pad >= now && end <= now + strip.clientWidth) {
    // Already in view: only make sure the left edge is not cutting a tab.
    const cut = Array.from(strip.children)
      .map(box)
      .find((b) => b.left < now + pad && b.right > now + pad);
    if (!cut) return now;
    // Back to the cut tab's start if the chosen one still fits, else on to the next tab.
    const back = Math.max(0, cut.left - pad);
    return end <= back + strip.clientWidth ? back : cut.right - pad;
  }
  // Whole pixels, rounded down, when it scrolls to a tab out of sight: a
  // browser rounds a fractional scroll, and rounding up cut a sliver off the
  // tab it was meant to show.
  const before = active.previousElementSibling;
  if (before && end - (box(before).left - pad) <= strip.clientWidth) return Math.max(0, Math.floor(box(before).left - pad));
  return Math.max(0, Math.floor(start - pad));
}

/**
 * How much room to add after the last tab so the strip, scrolled as far as
 * it goes, starts on a tab's edge.
 *
 * Scrolling to show the last tab left the strip wherever its width ran out,
 * often part way through the tab before ("verdue" of Overdue at a phone's
 * edge), and tabScrollLeft could not move it on: there was no further to
 * scroll. With this much more at the end it can, and the strip ends with a
 * little empty track rather than starting with a stray piece of a word.
 * Worked out from where the tabs sit in the content, so the room it adds
 * never changes its own answer.
 */
export function endRoom(strip: HTMLElement): number {
  const tabs = Array.from(strip.children);
  if (tabs.length === 0) return 0;
  const pad = parseFloat(getComputedStyle(strip).paddingLeft) || 0;
  const origin = strip.getBoundingClientRect().left + strip.clientLeft - strip.scrollLeft;
  const lefts = tabs.map((t) => t.getBoundingClientRect().left - origin - pad);
  const end = tabs[tabs.length - 1].getBoundingClientRect().right - origin + pad;
  const furthest = end - strip.clientWidth;
  if (furthest <= 0.5) return 0;
  // The first tab edge at or past where the strip stops; none when the last
  // tab is wider than the strip itself.
  const next = lefts.filter((x) => x >= furthest - 0.5).sort((a, b) => a - b)[0];
  return next === undefined ? 0 : Math.max(0, Math.ceil(next - furthest));
}

/**
 * Calls `show` again whenever a row's items change size or come and go (a
 * count arrives, the web font loads, a tab is added), any of which can push
 * the chosen one out of sight. A row already showing it whole is left alone
 * by `tabScrollLeft`, so this never fights somebody scrolling it. Returns the
 * function that stops it.
 */
export function keepShowing(row: HTMLElement, show: () => void): () => void {
  const sizes = new ResizeObserver(show);
  const watch = () => {
    sizes.disconnect();
    [row, ...Array.from(row.children)].forEach((el) => sizes.observe(el));
  };
  watch();
  const changes = new MutationObserver(() => {
    watch();
    show();
  });
  changes.observe(row, { childList: true, subtree: true, characterData: true });
  return () => {
    sizes.disconnect();
    changes.disconnect();
  };
}

/**
 * A row of tabs that scrolls sideways when it does not fit, as it does on a
 * phone, and says so.
 *
 * With the scrollbar hidden, a strip of nine tabs cut off at the screen's edge
 * looked like a strip of four, and a deep link to the seventh opened with it out
 * of sight. Here the chosen tab is always brought into view, with the one
 * before it when both fit (see tabScrollLeft), and a fade at either end says
 * there is more that way.
 */
export function ScrollTabsList({
  value,
  className,
  wrapperClassName,
  fadeClassName = 'from-muted',
  children,
  ...rest
}: {
  /** The chosen tab, so a change of it scrolls it into view. */
  value: string;
  className?: string;
  wrapperClassName?: string;
  /** The colour the ends fade into: the strip's own background. */
  fadeClassName?: string;
  children: ReactNode;
  'aria-label'?: string;
}) {
  const [strip, setStrip] = useState<HTMLDivElement | null>(null);
  useEffect(() => {
    if (!strip) return;
    // Scrolled by hand rather than with scrollIntoView, which also scrolls the
    // page vertically to bring the strip itself into view.
    const show = () => {
      // Room first, so the scroll below can reach a tab's edge (see endRoom).
      const room = endRoom(strip);
      const padRight = room > 0 ? `${(parseFloat(getComputedStyle(strip).paddingLeft) || 0) + room}px` : '';
      if (strip.style.paddingRight !== padRight) strip.style.paddingRight = padRight;
      const active = strip.querySelector<HTMLElement>('[data-state="active"]');
      if (active) strip.scrollTo({ left: tabScrollLeft(strip, active) });
    };
    show();
    return keepShowing(strip, show);
  }, [value, strip]);
  const hidden = useHiddenSides(strip);
  return (
    <div className={cn('relative flex min-w-0 max-w-full', wrapperClassName)}>
      <TabsList
        ref={setStrip}
        className={cn('w-full justify-start overflow-x-auto scrollbar-hide md:w-auto', className)}
        {...rest}
      >
        {children}
      </TabsList>
      {hidden.left && (
        <div
          aria-hidden
          data-testid="tabs-more-left"
          // Solid for its first few pixels, over the padding of the tab
          // there, so its text fades in rather than starting at the edge.
          className={cn('pointer-events-none absolute inset-y-0 left-0 w-10 rounded-l-md bg-gradient-to-r from-30% to-transparent', fadeClassName)}
        />
      )}
      {hidden.right && (
        <div
          aria-hidden
          data-testid="tabs-more-right"
          className={cn('pointer-events-none absolute inset-y-0 right-0 w-10 rounded-r-md bg-gradient-to-l to-transparent', fadeClassName)}
        />
      )}
    </div>
  );
}
