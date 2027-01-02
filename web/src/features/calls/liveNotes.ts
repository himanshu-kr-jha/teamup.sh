import type { MeetingMinutes } from '@/shared/api/client';

/**
 * The Notes tab in a call (the Call board). The note-taker saves what was said
 * one stretch at a time, so the tab reads those as they are saved, through the
 * minutes endpoint that gives them only to people allowed to read the notes.
 * It is not word by word: a line appears once its stretch is saved.
 */

/** How often the open tab asks for what has been saved since. */
export const LIVE_NOTES_EVERY_MS = 5000;

/** The line over the notes: where they stand. 'none' is a call with no notes at all. */
export function liveNotesNote(status: MeetingMinutes['status'] | 'none', lines: number): string {
  switch (status) {
    case 'none':
      return 'The note-taker is not taking notes in this call. Anybody in it can turn notes on.';
    case 'taking':
      return lines === 0
        ? 'Nothing written down yet. What the note-taker saves shows here every few seconds.'
        : 'What the note-taker has saved so far. It updates every few seconds; the minutes come after the call.';
    case 'writing':
      return 'The call has ended and the minutes are being written.';
    case 'ready':
      return 'The minutes are ready.';
    case 'failed':
      return 'The minutes could not be written.';
    case 'empty':
      return 'Nothing was heard that could be written down.';
  }
}
