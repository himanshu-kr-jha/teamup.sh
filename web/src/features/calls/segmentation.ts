// How the camera processor (cameraProcessor.ts) has MediaPipe find the person
// in each frame, on a computer with a graphics card and on one without.

/**
 * Whether a WebGL renderer, as the browser names it, draws in software, as on a
 * computer without a graphics card or with one the browser will not use:
 * SwiftShader in Chrome, llvmpipe or softpipe on Linux, Microsoft's Basic
 * Render Driver on Windows.
 */
export function isSoftwareRenderer(renderer: string): boolean {
  return /swiftshader|llvmpipe|softpipe|software|basic render/i.test(renderer);
}

/** The longest side of the picture MediaPipe is given: a little over its model's 256. */
export const SEGMENT_EDGE = 320;

/**
 * The size a frame is brought down to for MediaPipe, keeping its shape; null
 * when it is no larger than that already.
 */
export function segmentSize(width: number, height: number, edge = SEGMENT_EDGE): { width: number; height: number } | null {
  const scale = edge / Math.max(width, height);
  if (!(scale < 1)) return null;
  return { width: Math.max(1, Math.round(width * scale)), height: Math.max(1, Math.round(height * scale)) };
}
