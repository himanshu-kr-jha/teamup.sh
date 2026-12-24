import { describe, expect, it } from 'vitest';
import { recordingLength, recordingSize, stoppedText } from './recordingModel';

describe('what a recording says', () => {
  it('says who stopped it, or why it stopped by itself', () => {
    expect(stoppedText({ stoppedByName: 'Asha Rao' })).toBe('Recording stopped by Asha Rao');
    expect(stoppedText({ reason: 'Nobody was left in the call' })).toBe('Recording stopped. Nobody was left in the call.');
    expect(stoppedText({ reason: 'Recording stopped after 3 hours, the longest a recording can be' })).toBe(
      'Recording stopped after 3 hours, the longest a recording can be'
    );
    expect(stoppedText({ reason: 'The recording did not start. Try again.' })).toBe(
      'Recording stopped. The recording did not start. Try again.'
    );
    expect(stoppedText({})).toBe('Recording stopped');
  });

  it('gives its length as a clock does', () => {
    expect(recordingLength(42_000)).toBe('0:42');
    expect(recordingLength(540_000)).toBe('9:00');
    expect(recordingLength(3_725_000)).toBe('1:02:05');
    expect(recordingLength(null)).toBe('');
  });

  it('gives its size in the unit that reads best', () => {
    expect(recordingSize(860_160)).toBe('840 KB');
    expect(recordingSize(52_428_800)).toBe('50 MB');
    expect(recordingSize(1_395_864_371)).toBe('1.3 GB');
    expect(recordingSize(undefined)).toBe('');
  });
});
