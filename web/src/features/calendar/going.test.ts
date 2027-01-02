import { describe, expect, it } from 'vitest';
import { goingText, meetingBadges } from './layout';

describe('how many are going', () => {
  it('says it as the board does', () => {
    expect(goingText({ yes: 3, maybe: 0, no: 1 })).toBe('3 going');
    expect(goingText({ yes: 1, maybe: 2, no: 0 })).toBe('1 going, 2 maybe');
    expect(goingText({ yes: 0, maybe: 0, no: 2 })).toBe('');
    expect(goingText(undefined)).toBe('');
  });
});

describe('the notes badges', () => {
  it('says Notes ready once the minutes are written, else Notes on', () => {
    expect(meetingBadges({ notesOn: true, notesReady: false })).toEqual(['Notes on']);
    expect(meetingBadges({ notesOn: true, notesReady: true })).toEqual(['Notes ready']);
    expect(meetingBadges({ notesOn: false, notesReady: true })).toEqual(['Notes ready']);
    expect(meetingBadges({})).toEqual([]);
  });
});
