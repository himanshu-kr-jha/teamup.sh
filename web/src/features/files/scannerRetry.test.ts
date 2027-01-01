import { describe, expect, it } from 'vitest';
import { AxiosError, AxiosHeaders } from 'axios';
import { finishWhileScannerDown, scannerDown } from './scannerRetry';

const answer = (status: number, data: object) =>
  new AxiosError(String(status), 'ERR_BAD_RESPONSE', undefined, undefined, {
    status,
    statusText: '',
    headers: {},
    config: { headers: new AxiosHeaders() },
    data,
  });
const down = () => answer(503, { code: 'SCANNER_UNAVAILABLE', error: 'TeamUp cannot check files for viruses right now.' });
const noWait = async () => undefined;

// Stage 11: while the scanner does not answer, the same completion is asked
// for again; the file is not uploaded again under a new key.
describe('finishing an upload while the scanner is down', () => {
  it('asks for the same completion again until it answers', async () => {
    let calls = 0;
    const done = await finishWhileScannerDown(
      async () => {
        calls++;
        if (calls < 3) throw down();
        return 'recorded';
      },
      [1, 1, 1],
      noWait
    );
    expect(done).toBe('recorded');
    expect(calls).toBe(3);
  });

  it('gives the refusal back after the last wait', async () => {
    let calls = 0;
    let caught: unknown = null;
    try {
      await finishWhileScannerDown(
        async () => {
          calls++;
          throw down();
        },
        [1, 1],
        noWait
      );
    } catch (err) {
      caught = err;
    }
    expect(scannerDown(caught)).toBe(true);
    expect(calls).toBe(3);
  });

  it('does not ask again for any other refusal', async () => {
    let calls = 0;
    let caught: unknown = null;
    try {
      await finishWhileScannerDown(
        async () => {
          calls++;
          throw answer(422, { code: 'INFECTED', error: 'x carries a virus' });
        },
        [1, 1],
        noWait
      );
    } catch (err) {
      caught = err;
    }
    expect(caught).toBeInstanceOf(AxiosError);
    expect(calls).toBe(1);
  });
});
