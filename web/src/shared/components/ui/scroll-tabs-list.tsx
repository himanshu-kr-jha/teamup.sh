import { useEffect, useState, type CSSProperties, type ReactNode } from 'react';
import { TabsList } from './tabs';
import { cn } from '@/shared/utils/cn';
import { hiddenSides } from '@/shared/utils/hiddenSides';

/**
 * How much of a tab cut by the strip's left edge still shows, in pixels: 0
 * when the edge falls between tabs.
 *
 * A strip scrolled as far as it goes, to show the last tab, can be left with
 * the tab before it cut ("verdue" of Overdue at a phone's edge), and there is
 * no further to scroll. The fade there covers that much, so the strip starts
 * on a whole tab rather than a stray piece of a word. Elsewhere it is 0.
 */
export function leftScrap(strip: HTMLElement): number {
  // Only at the far end: a strip that can still scroll is scrolled onto a
  // tab's edge by tabScrollLeft, or is being scrolled by somebody's finger.
  const { left, right } = hiddenSides(strip.scrollLeft, strip.clientWidth, strip.scrollWidth);
  if (!left || right) return 0;
  const edge = strip.getBoundingClientRect().left + strip.clientLeft;
  for (const tab of Array.from(strip.children)) {
    const r = tab.getBoundingClientRect();
    if (r.left < edge - 0.5 && r.right > edge + 0.5) return Math.ceil(r.right - edge);
  }
  return 0;
}

/** Which ends of the strip are hiding tabs, kept up to date as it scrolls or resizes. */
function useHiddenSides(strip: HTMLElement | null) {
  const [sides, setSides] = useState({ left: false, right: false, scrap: 0 });
  useEffect(() => {
    if (!strip) return;
    const update = () => {
      const next = { ...hiddenSides(strip.scrollLeft, strip.clientWidth, strip.scrollWidth), scrap: leftScrap(strip) };
      setSides((now) => (now.left === next.left && now.right === next.right && now.scrap === next.scrap ? now : next));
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
  const before = active.previousElementSibling;
  if (before && end - (box(before).left - pad) <= strip.clientWidth) return Math.max(0, box(before).left - pad);
  return Math.max(0, start - pad);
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
          data-covers={hidden.scrap}
          // Solid over whatever piece of a cut tab is left at the edge (see
          // leftScrap), then fading: the strip starts on a whole tab, and
          // the fade still says there is more that way.
          style={
            hidden.scrap > 0
              ? ({ width: hidden.scrap + 40, '--tw-gradient-from-position': `${hidden.scrap + 4}px` } as CSSProperties)
              : undefined
          }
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
