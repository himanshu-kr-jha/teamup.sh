import { describe, expect, it } from 'vitest';
import {
  ENTER_AFTER_MS,
  MAX_RECOVER_MS,
  RECOVER_AFTER_MS,
  bannerText,
  createLinkWatch,
  judge,
  loadChoices,
  lossBetween,
  pauseReasonOf,
  saveChoices,
  type Verdict,
} from './lowConnectionModel';

/** Feeds a verdict every `step` ms from `from` for `ms`, and returns the time after. */
function feed(watch: ReturnType<typeof createLinkWatch>, verdict: Verdict, from: number, ms: number, step = 1000) {
  let t = from;
  for (; t < from + ms; t += step) watch.take(verdict, t);
  return t;
}

describe('judge', () => {
  it('calls a reading bad on loss or delay that break up a voice, or on LiveKit losing the connection', () => {
    expect(judge({ quality: 'lost' })).toBe('bad');
    expect(judge({ quality: 'excellent', loss: 0.1 })).toBe('bad');
    expect(judge({ quality: 'good', rttMs: 900 })).toBe('bad');
  });

  it('believes LiveKit saying poor when the figures show strain, or there are none', () => {
    expect(judge({ quality: 'poor' })).toBe('bad');
    expect(judge({ quality: 'poor', loss: 0.04, rttMs: 30 })).toBe('bad');
    expect(judge({ quality: 'poor', loss: 0, rttMs: 450 })).toBe('bad');
    expect(judge({ quality: 'poor', loss: 0, rttMs: 20, jitterMs: 120 })).toBe('bad');
    expect(judge({ quality: 'poor', loss: 0, rttMs: 20, sendingVideo: true, outgoingBps: 90_000 })).toBe('bad');
  });

  it('does not blame the connection for a busy computer: LiveKit poor on a clean line is only fair', () => {
    expect(judge({ quality: 'poor', loss: 0, rttMs: 3, sendingVideo: true, outgoingBps: 5_000_000 })).toBe('fair');
    // Jitter or a small sending estimate alone are not enough either.
    expect(judge({ quality: 'good', jitterMs: 120 })).toBe('fair');
    expect(judge({ quality: 'good', sendingVideo: true, outgoingBps: 90_000 })).toBe('good');
  });

  it('does not hold a small sending estimate against somebody sending only their voice', () => {
    expect(judge({ quality: 'excellent', sendingVideo: false, outgoingBps: 90_000 })).toBe('good');
  });

  it('calls it good only when LiveKit and the figures agree, and fair in between', () => {
    expect(judge({ quality: 'excellent', loss: 0.01, rttMs: 40, jitterMs: 5 })).toBe('good');
    expect(judge({ quality: 'good' })).toBe('good');
    expect(judge({ quality: 'good', loss: 0.05 })).toBe('fair');
    expect(judge({ quality: 'unknown' })).toBe('fair');
  });
});

describe('createLinkWatch', () => {
  it('goes weak only once a bad run has lasted', () => {
    const w = createLinkWatch();
    let t = feed(w, 'bad', 0, ENTER_AFTER_MS);
    expect(w.weak).toBe(false);
    w.take('bad', t);
    expect(w.weak).toBe(true);
    t += 1000;
    expect(w.take('bad', t)).toBe(true);
  });

  it('never acts on a blip, however often it comes', () => {
    const w = createLinkWatch();
    let t = 0;
    for (let i = 0; i < 20; i++) {
      t = feed(w, 'bad', t, 3_000);
      t = feed(w, 'good', t, 6_000);
    }
    expect(w.weak).toBe(false);
  });

  it('lets one good reading inside a bad run pass', () => {
    const w = createLinkWatch();
    let t = feed(w, 'bad', 0, 3_000);
    w.take('good', t);
    t += 1000;
    feed(w, 'bad', t, 4_000);
    expect(w.weak).toBe(true);
  });

  it('comes back only after a long run of good readings, which anything else starts again', () => {
    const w = createLinkWatch();
    let t = feed(w, 'bad', 0, ENTER_AFTER_MS + 1000);
    expect(w.weak).toBe(true);
    t = feed(w, 'good', t, RECOVER_AFTER_MS - 2000);
    w.take('fair', t);
    t += 1000;
    t = feed(w, 'good', t, RECOVER_AFTER_MS);
    expect(w.weak).toBe(true);
    w.take('good', t);
    expect(w.weak).toBe(false);
  });

  it('waits longer each time video coming back makes it weak again, up to a limit', () => {
    const w = createLinkWatch();
    let t = 0;
    const waits: number[] = [];
    for (let i = 0; i < 6; i++) {
      t = feed(w, 'bad', t, ENTER_AFTER_MS + 1000);
      expect(w.weak).toBe(true);
      waits.push(w.recoverAfterMs);
      t = feed(w, 'good', t, w.recoverAfterMs + 1000);
      expect(w.weak).toBe(false);
    }
    expect(waits.slice(0, 3)).toEqual([RECOVER_AFTER_MS, RECOVER_AFTER_MS * 2, RECOVER_AFTER_MS * 4]);
    expect(Math.max(...waits)).toBe(MAX_RECOVER_MS);

    // A long good stretch forgives the relapses.
    t = feed(w, 'good', t, 5 * 60_000);
    feed(w, 'bad', t, ENTER_AFTER_MS + 1000);
    expect(w.recoverAfterMs).toBe(RECOVER_AFTER_MS);
  });

  it('can start weak, as after a reload in the middle of it', () => {
    const w = createLinkWatch({ startWeak: true });
    expect(w.take('bad', 0)).toBe(true);
  });
});

describe('lossBetween', () => {
  it('is the share lost since the last reading, and nothing across a reset', () => {
    expect(lossBetween(undefined, { lost: 5, received: 95 })).toBeUndefined();
    expect(lossBetween({ lost: 5, received: 95 }, { lost: 15, received: 185 })).toBeCloseTo(0.1);
    expect(lossBetween({ lost: 50, received: 950 }, { lost: 0, received: 10 })).toBeUndefined();
    expect(lossBetween({ lost: 5, received: 95 }, { lost: 5, received: 95 })).toBeUndefined();
  });
});

describe('the words', () => {
  it('reads the attribute others see, and nothing else', () => {
    expect(pauseReasonOf({ videoPaused: 'weak' })).toBe('weak');
    expect(pauseReasonOf({ videoPaused: 'audioOnly' })).toBe('audioOnly');
    expect(pauseReasonOf({ videoPaused: 'something' })).toBeNull();
    expect(pauseReasonOf(undefined)).toBeNull();
  });

  it('says what is off, and why', () => {
    expect(bannerText('weak', { cameraWasOn: true, secondCamera: false })).toMatch(/camera is off and other people.s videos are paused/);
    expect(bannerText('weak', { cameraWasOn: false, secondCamera: false })).not.toMatch(/camera/);
    expect(bannerText('weak', { cameraWasOn: true, secondCamera: true, device: 'phone' })).toMatch(/this phone is weak, so its camera is paused/);
    expect(bannerText('audioOnly', { cameraWasOn: false, secondCamera: false })).toMatch(/^Audio only is on/);
  });
});

describe('choices kept through a reload', () => {
  it('keeps them per call, and forgets them when there is nothing to keep', () => {
    const store = new Map<string, string>();
    const storage = {
      getItem: (k: string) => store.get(k) ?? null,
      setItem: (k: string, v: string) => void store.set(k, v),
      removeItem: (k: string) => void store.delete(k),
    } as unknown as Storage;
    saveChoices(storage, 'call-1', { audioOnly: true });
    expect(loadChoices(storage, 'call-1')).toEqual({ audioOnly: true, override: false, cameraWasOn: false });
    expect(loadChoices(storage, 'call-2')).toEqual({});
    saveChoices(storage, 'call-1', {});
    expect(store.size).toBe(0);
    store.set('teamup.lowConnection.call-3', '{not json');
    expect(loadChoices(storage, 'call-3')).toEqual({});
    expect(loadChoices(null, 'call-1')).toEqual({});
  });
});
