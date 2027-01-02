import { describe, expect, it } from 'vitest';
import { LIVE_NOTES_EVERY_MS, liveNotesNote } from './liveNotes';

describe('the Notes tab in a call', () => {
  it('says the notes are what has been saved so far while they are being taken', () => {
    expect(liveNotesNote('taking', 0)).toBe('Nothing written down yet. What the note-taker saves shows here every few seconds.');
    expect(liveNotesNote('taking', 3)).toBe('What the note-taker has saved so far. It updates every few seconds; the minutes come after the call.');
  });

  it('says so when there is no note-taker in this call', () => {
    expect(liveNotesNote('none', 0)).toBe('The note-taker is not taking notes in this call. Anybody in it can turn notes on.');
  });

  it('says what happened once the call is over', () => {
    expect(liveNotesNote('writing', 4)).toBe('The call has ended and the minutes are being written.');
    expect(liveNotesNote('ready', 4)).toBe('The minutes are ready.');
    expect(liveNotesNote('failed', 4)).toBe('The minutes could not be written.');
    expect(liveNotesNote('empty', 0)).toBe('Nothing was heard that could be written down.');
  });

  it('asks again often enough to feel live, and no more', () => {
    expect(LIVE_NOTES_EVERY_MS).toBeGreaterThanOrEqual(3000);
    expect(LIVE_NOTES_EVERY_MS).toBeLessThanOrEqual(10000);
  });
});
