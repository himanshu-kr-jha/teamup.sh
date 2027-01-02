import { describe, expect, it } from 'vitest';
import { gestureOf, HOLD_MS, swipeDone, LIST_ORDER, listOrdered } from './phoneGestures';

describe('a finger on a phone row', () => {
  it('that stays put for long enough is a press and hold', () => {
    expect(gestureOf({ dx: 2, dy: 3, ms: HOLD_MS })).toBe('hold');
    expect(gestureOf({ dx: 2, dy: 3, ms: HOLD_MS - 50 })).toBe('pending');
  });

  it('that moves sideways, to the right, more than it moves down is a swipe', () => {
    expect(gestureOf({ dx: 24, dy: 4, ms: 80 })).toBe('swipe');
    expect(gestureOf({ dx: -24, dy: 4, ms: 80 })).toBe('scroll');
  });

  it('that moves down is the page scrolling, never a swipe or a hold', () => {
    expect(gestureOf({ dx: 4, dy: 24, ms: 80 })).toBe('scroll');
    expect(gestureOf({ dx: 12, dy: 20, ms: HOLD_MS + 100 })).toBe('scroll');
  });
});

describe('a swipe', () => {
  it('marks the task done once it has gone a third of the row', () => {
    expect(swipeDone(120, 360)).toBe(true);
    expect(swipeDone(100, 360)).toBe(false);
  });
});

describe('the list layout', () => {
  it('puts what is moving first, as the boards draw it', () => {
    expect(LIST_ORDER).toEqual(['in_progress', 'in_review', 'todo', 'blocked', 'done']);
    const groups = ['todo', 'in_progress', 'in_review', 'blocked', 'done'].map((id) => ({ id, status: id }));
    expect(listOrdered(groups).map((g) => g.id)).toEqual(LIST_ORDER);
    const people = [{ id: 'b' }, { id: 'a' }];
    expect(listOrdered(people)).toEqual(people);
  });
});
