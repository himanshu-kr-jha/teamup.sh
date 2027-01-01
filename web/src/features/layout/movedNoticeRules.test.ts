// @vitest-environment happy-dom
import { beforeEach, describe, expect, it } from 'vitest';
import { dismissMovedNotice, MOVED_NOTICE, movedNotice, shouldShowMovedNotice } from './movedNoticeRules';

beforeEach(() => localStorage.clear());

describe('the notice of where things moved', () => {
  it('is shown to somebody who used the app before the new look', () => {
    expect(shouldShowMovedNotice({ tourCompletedAt: '2026-12-01T10:00:00Z' })).toBe(true);
  });

  it('is not shown to somebody new: the welcome tour shows them the new look', () => {
    expect(shouldShowMovedNotice({ tourCompletedAt: null })).toBe(false);
    // Not known yet: nothing until the server says.
    expect(shouldShowMovedNotice({ tourCompletedAt: undefined })).toBe(false);
    expect(shouldShowMovedNotice(null)).toBe(false);
  });

  it('is shown once: dismissed, it does not come back', () => {
    dismissMovedNotice();
    expect(shouldShowMovedNotice({ tourCompletedAt: '2026-12-01T10:00:00Z' })).toBe(false);
  });

  it('says where each place went', () => {
    const text = MOVED_NOTICE.join(' ');
    for (const words of ['Calls', 'Calendar', 'Meeting notes', 'Meetings', 'Projects', 'Tasks', 'Settings', 'account menu']) {
      expect(text).toContain(words);
    }
  });

  it('on a phone, says the account things and Drive are under More, not at the foot of a sidebar it does not have', () => {
    const text = movedNotice('phone').join(' ');
    for (const words of ['Calls', 'Calendar', 'Meetings', 'Drive', 'Settings', 'More']) expect(text).toContain(words);
    expect(text).not.toContain('sidebar');
    expect(movedNotice('computer')).toEqual(MOVED_NOTICE);
  });
});
