// @vitest-environment happy-dom
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { focusWhenFree } from './composerFocus';

describe('focusWhenFree', () => {
  // Frames and the clock are driven by hand: one frame is 16 ms.
  let clock = 0;
  let frames: FrameRequestCallback[] = [];
  const frame = (count = 1) => {
    for (let i = 0; i < count; i++) {
      clock += 16;
      const due = frames;
      frames = [];
      due.forEach((f) => f(clock));
    }
  };
  let box: HTMLTextAreaElement;
  let button: HTMLButtonElement;
  let stop = () => {};

  beforeEach(() => {
    clock = 0;
    frames = [];
    vi.spyOn(performance, 'now').mockImplementation(() => clock);
    vi.stubGlobal('requestAnimationFrame', (f: FrameRequestCallback) => frames.push(f));
    vi.stubGlobal('cancelAnimationFrame', () => {
      frames = [];
    });
    document.body.innerHTML = '<button>Menu</button><textarea aria-label="Message"></textarea>';
    button = document.querySelector('button')!;
    box = document.querySelector('textarea')!;
  });

  afterEach(() => {
    stop();
    vi.restoreAllMocks();
    vi.unstubAllGlobals();
    document.body.innerHTML = '';
  });

  it('puts the cursor in the box', () => {
    stop = focusWhenFree(() => box);
    frame();
    expect(document.activeElement).toBe(box);
  });

  it('takes the cursor back from a menu that hands focus to its button just after', () => {
    stop = focusWhenFree(() => box);
    frame();
    button.focus();
    frame();
    expect(document.activeElement).toBe(box);
  });

  it('waits for a menu to go before taking the cursor', () => {
    document.body.insertAdjacentHTML('beforeend', '<div role="menu"></div>');
    stop = focusWhenFree(() => box);
    frame(3);
    expect(document.activeElement).not.toBe(box);
    document.querySelector('[role="menu"]')!.remove();
    frame();
    expect(document.activeElement).toBe(box);
  });

  it('lets go once somebody types, so leaving the box afterwards sticks', () => {
    stop = focusWhenFree(() => box);
    frame();
    box.dispatchEvent(new KeyboardEvent('keydown', { key: 'g', bubbles: true }));
    box.blur();
    frame();
    expect(document.activeElement).not.toBe(box);
  });

  it('lets go once somebody clicks, so a click elsewhere keeps its focus', () => {
    stop = focusWhenFree(() => box);
    frame();
    button.dispatchEvent(new PointerEvent('pointerdown', { bubbles: true }));
    button.focus();
    frame();
    expect(document.activeElement).toBe(button);
  });

  it('holds nothing when somebody put the cursor in the box first', () => {
    // A slow first render: the box was clicked into and typed in before this ran.
    box.focus();
    stop = focusWhenFree(() => box);
    frame();
    box.blur();
    frame();
    expect(document.activeElement).not.toBe(box);
  });
});
