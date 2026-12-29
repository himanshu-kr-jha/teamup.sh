// @vitest-environment happy-dom
import { describe, expect, it } from 'vitest';
import { tabScrollLeft } from './scroll-tabs-list';

/** A strip of tabs with the given widths, laid out side by side, scrolled to `scrollLeft`. */
function strip(widths: number[], clientWidth: number, scrollLeft: number) {
  const el = document.createElement('div');
  const rect = (left: number, width: number) => ({ left, right: left + width, width, top: 0, bottom: 0, height: 0, x: left, y: 0, toJSON: () => ({}) });
  // The strip is 100px from the window's left edge; its tabs move as it scrolls.
  el.getBoundingClientRect = () => rect(100, clientWidth) as DOMRect;
  let at = 0;
  const tabs = widths.map((w) => {
    const tab = document.createElement('button');
    const left = at;
    tab.getBoundingClientRect = () => rect(100 + left - scrollLeft, w) as DOMRect;
    at += w;
    el.appendChild(tab);
    return tab;
  });
  Object.defineProperty(el, 'clientWidth', { value: clientWidth });
  Object.defineProperty(el, 'scrollLeft', { value: scrollLeft, writable: true });
  return { el, tabs };
}

describe('tabScrollLeft', () => {
  // Overview 80, By person 90, Scrum 60, History 70, Contribution 100, in a 250 wide strip.
  const widths = [80, 90, 60, 70, 100];

  it('shows the tab before the chosen one whole when both fit', () => {
    const { el, tabs } = strip(widths, 200, 0);
    expect(tabScrollLeft(el, tabs[2])).toBe(80);
  });

  it('starts the strip on the chosen tab when the one before does not fit beside it', () => {
    const { el, tabs } = strip([80, 200, 200], 250, 0);
    expect(tabScrollLeft(el, tabs[2])).toBe(280);
  });

  it('leaves a strip alone that already shows the chosen tab and cuts nothing', () => {
    const { el, tabs } = strip(widths, 250, 80);
    expect(tabScrollLeft(el, tabs[2])).toBe(80);
  });

  // The browser scrolls a clicked tab into view before the strip does: the last
  // tab whole at the right edge, and a scrap of another at the left.
  it('never pushes a chosen tab that is in view back out of it', () => {
    const { el, tabs } = strip(widths, 250, 150);
    const left = tabScrollLeft(el, tabs[4]);
    expect(left).toBe(170);
    expect(400).toBeLessThanOrEqual(left + 250);
  });

  it('goes back to the start of a cut tab when the chosen one still fits', () => {
    const { el, tabs } = strip(widths, 250, 90);
    expect(tabScrollLeft(el, tabs[2])).toBe(80);
  });
});
