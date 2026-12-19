// @vitest-environment happy-dom
import { afterEach, describe, expect, it } from 'vitest';
import { SWIPE_DISTANCE, galleryPosition, inScreenOrder, positionLabel, swipeStep, toFetch } from './gallery';

// The image carousel (19 Dec): opening a picture steps through every picture of
// the place it was opened from, in the order they are on the screen, without
// wrapping at the ends; addresses are fetched for the one shown and the ones
// either side only.

afterEach(() => {
  document.body.innerHTML = '';
});

describe('galleryPosition: where a picture sits and what is either side', () => {
  const ids = ['a', 'b', 'c'];

  it('steps to the neighbours in the middle', () => {
    expect(galleryPosition(ids, 'b')).toEqual({ index: 1, total: 3, previous: 'a', next: 'c' });
  });

  it('has nothing before the first and nothing after the last: it does not wrap', () => {
    expect(galleryPosition(ids, 'a')).toEqual({ index: 0, total: 3, previous: null, next: 'b' });
    expect(galleryPosition(ids, 'c')).toEqual({ index: 2, total: 3, previous: 'b', next: null });
  });

  it('has no neighbours for a picture that is alone or not there', () => {
    expect(galleryPosition(['a'], 'a')).toEqual({ index: 0, total: 1, previous: null, next: null });
    expect(galleryPosition(ids, 'gone')).toEqual({ index: -1, total: 3, previous: null, next: null });
  });

  it('follows the picture, not its number, when pictures arrive above it', () => {
    const before = galleryPosition(['b', 'c'], 'b');
    const after = galleryPosition(['a', 'b', 'c'], 'b');
    expect(before.index).toBe(0);
    expect(after).toEqual({ index: 1, total: 3, previous: 'a', next: 'c' });
  });
});

describe('positionLabel: the count as it is read', () => {
  it('counts from one', () => {
    expect(positionLabel({ index: 2, total: 12 })).toBe('3 of 12');
    expect(positionLabel({ index: 0, total: 1 })).toBe('1 of 1');
  });

  it('says nothing for a picture that is not among them', () => {
    expect(positionLabel({ index: -1, total: 3 })).toBe('');
  });
});

describe('inScreenOrder: the pictures as they stand on the page', () => {
  function place(html: string) {
    document.body.innerHTML = html;
    return (id: string) => document.getElementById(id);
  }

  it('orders by where each element is, not by when it was put in', () => {
    const el = place(`
      <ol>
        <li><button id="one"></button></li>
        <li><span><button id="two"></button><button id="three"></button></span></li>
      </ol>`);
    const entries = [
      { id: 'three', element: el('three') },
      { id: 'one', element: el('one') },
      { id: 'two', element: el('two') },
    ];
    expect(inScreenOrder(entries).map((e) => e.id)).toEqual(['one', 'two', 'three']);
  });

  it('puts an older page of messages, added at the top later, first', () => {
    const el = place('<div id="list"><p id="newer"></p></div>');
    const older = document.createElement('p');
    older.id = 'older';
    el('list')!.prepend(older);
    const entries = [
      { id: 'newer', element: el('newer') },
      { id: 'older', element: el('older') },
    ];
    expect(inScreenOrder(entries).map((e) => e.id)).toEqual(['older', 'newer']);
  });

  it('puts one with no element on the page last, keeping the order among those', () => {
    const el = place('<p id="a"></p><p id="b"></p>');
    const detached = document.createElement('p');
    const entries = [
      { id: 'lost', element: null },
      { id: 'b', element: el('b') },
      { id: 'off', element: detached },
      { id: 'a', element: el('a') },
    ];
    expect(inScreenOrder(entries).map((e) => e.id)).toEqual(['a', 'b', 'lost', 'off']);
  });

  it('does not change the list it is given', () => {
    const el = place('<p id="a"></p><p id="b"></p>');
    const entries = [
      { id: 'b', element: el('b') },
      { id: 'a', element: el('a') },
    ];
    inScreenOrder(entries);
    expect(entries.map((e) => e.id)).toEqual(['b', 'a']);
  });
});

describe('swipeStep: a finger across the picture', () => {
  it('to the left brings the next picture, to the right the previous', () => {
    expect(swipeStep(-120, 10)).toBe('next');
    expect(swipeStep(120, -10)).toBe('previous');
  });

  it('is nothing when too short or more up and down than across', () => {
    expect(swipeStep(SWIPE_DISTANCE - 1, 0)).toBeNull();
    expect(swipeStep(-(SWIPE_DISTANCE - 1), 0)).toBeNull();
    expect(swipeStep(-80, 120)).toBeNull();
    expect(swipeStep(80, 80)).toBeNull();
  });

  it('counts from the swipe distance', () => {
    expect(swipeStep(-SWIPE_DISTANCE, 0)).toBe('next');
  });
});

describe('toFetch: the addresses asked for, never a whole long chat', () => {
  const ids = Array.from({ length: 200 }, (_, i) => `p${i}`);

  it('asks for the one shown first, then the ones either side', () => {
    expect(toFetch(ids, 'p50')).toEqual(['p50', 'p51', 'p49']);
  });

  it('asks for only what there is at the ends', () => {
    expect(toFetch(ids, 'p0')).toEqual(['p0', 'p1']);
    expect(toFetch(ids, 'p199')).toEqual(['p199', 'p198']);
    expect(toFetch(['solo'], 'solo')).toEqual(['solo']);
  });

  it('still asks for a picture that is not in the list', () => {
    expect(toFetch(ids, 'elsewhere')).toEqual(['elsewhere']);
  });
});
