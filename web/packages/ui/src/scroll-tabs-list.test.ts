// @vitest-environment happy-dom
import { describe, expect, it } from 'vitest';
import { endRoom, tabScrollLeft } from './scroll-tabs-list';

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

  // A browser keeps a strip's scroll to whole pixels: rounding 80.6 up to 81
  // cut a sliver off the tab before the chosen one.
  it('lands on a whole pixel at or before a tab that starts part way through one', () => {
    const { el, tabs } = strip([80.6, 90, 60.3, 70, 100], 200, 0);
    expect(tabScrollLeft(el, tabs[2])).toBe(80);
    const far = strip([80.6, 200.2, 200], 250, 0);
    expect(tabScrollLeft(far.el, far.tabs[2])).toBe(280);
  });
});

describe('endRoom', () => {
  // 400 of tabs: 80, 90, 60, 70, 100.
  const widths = [80, 90, 60, 70, 100];

  it('adds nothing to a strip that fits', () => {
    const { el } = strip(widths, 400, 0);
    expect(endRoom(el)).toBe(0);
  });

  // 250 wide, it stops 150 in, 70 into the 90 wide tab that starts at 80: 20
  // more and it can stop at 170, where the next tab starts.
  it('adds what it takes to stop on the next tab edge', () => {
    const { el } = strip(widths, 250, 0);
    expect(endRoom(el)).toBe(20);
  });

  it('gives the same answer however far it is scrolled', () => {
    expect(endRoom(strip(widths, 250, 150).el)).toBe(20);
    expect(endRoom(strip(widths, 250, 37).el)).toBe(20);
  });

  it('adds nothing when the strip already stops on an edge', () => {
    // 320 wide stops 80 in, where the second tab starts.
    expect(endRoom(strip(widths, 320, 0).el)).toBe(0);
  });

  it('adds nothing when the last tab is wider than the strip', () => {
    expect(endRoom(strip([80, 300], 200, 0).el)).toBe(0);
  });
});
