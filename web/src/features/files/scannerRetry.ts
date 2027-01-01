import type { AxiosError } from 'axios';

/**
 * Whether a request was refused because the virus scanner did not answer
 * (503, code SCANNER_UNAVAILABLE). The file is kept where it was put, so the
 * same completion can be asked for again.
 */
export function scannerDown(err: unknown): boolean {
  const e = err as AxiosError<{ code?: string }>;
  return e?.response?.status === 503 && e.response.data?.code === 'SCANNER_UNAVAILABLE';
}

/** How long to wait before each try again, in milliseconds. */
export const SCANNER_RETRY_WAITS = [5_000, 15_000, 30_000];

/**
 * Finishes an upload, asking for the same completion again while the virus
 * scanner does not answer: the bytes already sent stay where they are, so
 * nothing is sent twice. After the last wait the refusal, in its own words,
 * is the caller's to show.
 */
export async function finishWhileScannerDown<T>(
  finish: () => Promise<T>,
  waits: readonly number[] = SCANNER_RETRY_WAITS,
  sleep: (ms: number) => Promise<void> = (ms) => new Promise((resolve) => setTimeout(resolve, ms))
): Promise<T> {
  for (let attempt = 0; ; attempt++) {
    try {
      return await finish();
    } catch (err) {
      if (!scannerDown(err) || attempt >= waits.length) throw err;
      await sleep(waits[attempt]);
    }
  }
}
