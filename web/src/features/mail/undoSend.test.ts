import { afterEach, describe, expect, it, vi } from 'vitest';
import { UNDO_SEND_MS, holdWords, undoSend, waitOrUndo } from './undoSend';

// Undo send (MailCompose board): a message waits a few seconds on this side
// before it goes, and Undo in that time brings it back to the window.

afterEach(() => vi.useRealTimers());

describe('undo send', () => {
  it('goes after the wait when nobody presses Undo', async () => {
    vi.useFakeTimers();
    const waiting = waitOrUndo('k1');
    vi.advanceTimersByTime(UNDO_SEND_MS);
    await expect(waiting).resolves.toBe(true);
  });

  it('stays when Undo is pressed in time', async () => {
    vi.useFakeTimers();
    const waiting = waitOrUndo('k2');
    vi.advanceTimersByTime(1000);
    expect(undoSend('k2')).toBe(true);
    await expect(waiting).resolves.toBe(false);
    expect(undoSend('k2')).toBe(false);
  });

  it('says what is going and to whom', () => {
    expect(holdWords({ to: [{ address: 'pat@x.test', name: 'Pat Lee' }], inReplyTo: 'm1' }, 5)).toBe('Sending your reply to Pat in 5 s');
    expect(holdWords({ to: [{ address: 'pat@x.test' }, { address: 'sam@x.test' }] }, 3)).toBe('Sending your message to pat@x.test and 1 more in 3 s');
  });
});
