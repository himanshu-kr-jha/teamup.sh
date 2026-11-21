// Whether the camera's background should leave the page room between frames.
//
// Each frame through the background holds the page while it is worked on: about
// 10 ms with a graphics card, a few hundred without one. Back to back, they left
// no time to join the call, open the microphone and start noise cancellation,
// so a call took seconds longer to start (cameraProcessor.ts, runFrames). Once
// those are up the frames run at full rate again: a slower picture for the whole
// call is not worth it.
//
// Pacing is asked for as a call starts, for at most START_MS, and ended as soon
// as the call has connected and the microphone is ready (NoiseControls.tsx).

/** The longest a start is paced for. */
export const START_MS = 6_000;

let until = 0;

/** Paces the frames from now, for `ms` at most, or until stopPacing. */
export function paceFrames(ms = START_MS) {
  until = Math.max(until, now() + ms);
}

/** Back to full rate. */
export function stopPacing() {
  until = 0;
}

/** Whether frames are being paced now. */
export function pacing(): boolean {
  return now() < until;
}

const now = () => (typeof performance === 'undefined' ? Date.now() : performance.now());
