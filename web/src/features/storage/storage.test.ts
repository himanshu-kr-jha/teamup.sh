import { describe, expect, it } from 'vitest';
import {
  BANNER_HIDDEN_FOR_MS,
  GB,
  MAX_QUOTA_GB,
  bannerFor,
  formatBytes,
  parseQuotaGB,
  quotaLabel,
  stateOf,
  usageLine,
  usedFraction,
  type StorageMe,
} from './storage';

// Drive stage 1: what the Settings card, the banner and the Organization
// Storage tab work out from GET /storage/me and the admin routes. Written
// before the build, from .scratch/drive/spec.md section 1 and Q-6, Q-15,
// Q-17, Q-26 to Q-28, Q-31, Q-32; the module's shape is in
// .scratch/drive/stage-1-test-contract.md.

const FIVE_GB = 5 * GB;

function me(over: Partial<StorageMe> = {}): StorageMe {
  return {
    usedBytes: 0,
    quotaBytes: FIVE_GB,
    state: 'ok',
    orgState: 'ok',
    orgQuotaBytes: null,
    breakdown: { myFiles: 0, trash: 0, chat: 0, tasks: 0, meetings: 0, mail: 0 },
    ...over,
  };
}

const NOW = Date.UTC(2026, 11, 17, 12, 0, 0);
const HOUR = 60 * 60 * 1000;

describe('formatBytes', () => {
  it('reads as the server writes sizes in a refusal (files.HumanBytes)', () => {
    expect(formatBytes(0)).toBe('0 bytes');
    expect(formatBytes(50)).toBe('50 bytes');
    expect(formatBytes(1000)).toBe('1000 bytes');
    expect(formatBytes(1024)).toBe('1 KB');
    expect(formatBytes(1536)).toBe('1.5 KB');
    expect(formatBytes(10000)).toBe('9.8 KB');
    expect(formatBytes(120 * 1024 * 1024)).toBe('120 MB');
    expect(formatBytes(1288490189)).toBe('1.2 GB');
    expect(formatBytes(4939212390)).toBe('4.6 GB');
    expect(formatBytes(FIVE_GB)).toBe('5 GB');
    expect(formatBytes(20 * GB)).toBe('20 GB');
    expect(formatBytes(500 * GB)).toBe('500 GB');
  });

  it('counts a gigabyte as 1,073,741,824 bytes, so 5 GB is 5,368,709,120', () => {
    expect(GB).toBe(1073741824);
    expect(FIVE_GB).toBe(5368709120);
  });
});

describe('stateOf (Q-6, Q-15, Q-18)', () => {
  it('warns from exactly 90% and is full from exactly 100%', () => {
    expect(stateOf(899, 1000)).toBe('ok');
    expect(stateOf(900, 1000)).toBe('warning');
    expect(stateOf(999, 1000)).toBe('warning');
    expect(stateOf(1000, 1000)).toBe('full');
    expect(stateOf(5000, 1000)).toBe('full');
  });

  it('uses whole numbers, 10 × U ≥ 9 × Q, with no rounding', () => {
    expect(stateOf(6, 7)).toBe('ok');
    expect(stateOf(10, 11)).toBe('warning');
  });

  it('is never warning or full with no limit, and always full at a quota of 0', () => {
    expect(stateOf(10 * 1024 * GB, null)).toBe('ok');
    expect(stateOf(0, 0)).toBe('full');
  });
});

describe('usageLine and usedFraction (Q-26)', () => {
  it('says how much of how much', () => {
    expect(usageLine(1288490189, FIVE_GB)).toBe('1.2 GB of 5 GB used');
    expect(usageLine(0, FIVE_GB)).toBe('0 bytes of 5 GB used');
    expect(usageLine(1288490189, null)).toBe('1.2 GB used, no limit');
  });

  it('fills the bar by the share used, never past full', () => {
    expect(usedFraction(0, 1000)).toBe(0);
    expect(usedFraction(250, 1000)).toBe(0.25);
    expect(usedFraction(1000, 1000)).toBe(1);
    expect(usedFraction(3000, 1000)).toBe(1);
    expect(usedFraction(5, 0)).toBe(1);
    expect(usedFraction(5 * GB, null)).toBe(0);
  });
});

describe('quotaLabel (Q-31)', () => {
  it('names a quota as the People list shows it', () => {
    expect(quotaLabel(FIVE_GB, true)).toBe('5 GB (default)');
    expect(quotaLabel(20 * GB, false)).toBe('20 GB');
    expect(quotaLabel(null, false)).toBe('No limit');
    expect(quotaLabel(0, false)).toBe('0 bytes');
  });
});

describe('parseQuotaGB (Q-32)', () => {
  const error = 'Enter a number of GB from 0 to 102,400, with at most one decimal.';

  it('takes 0 to 102,400 GB with at most one decimal', () => {
    expect(MAX_QUOTA_GB).toBe(102400);
    expect(parseQuotaGB('20')).toEqual({ bytes: 20 * GB });
    expect(parseQuotaGB(' 20 ')).toEqual({ bytes: 20 * GB });
    expect(parseQuotaGB('0')).toEqual({ bytes: 0 });
    expect(parseQuotaGB('0.5')).toEqual({ bytes: GB / 2 });
    expect(parseQuotaGB('1.2')).toEqual({ bytes: 1288490189 });
    expect(parseQuotaGB('102400')).toEqual({ bytes: 102400 * GB });
  });

  it('refuses anything else with the same words', () => {
    for (const bad of ['0.05', '200000', '102400.1', '1.25', '-1', '', '   ', 'abc', '1e3', '20 GB', '1,5']) {
      expect(parseQuotaGB(bad), bad).toEqual({ error });
    }
  });
});

describe('bannerFor (Q-27, Q-28, Q-47)', () => {
  const none = { canManage: false, dismissedAt: null, now: NOW };

  it('shows nothing while there is room', () => {
    expect(bannerFor(me({ usedBytes: GB }), none)).toBeNull();
    expect(bannerFor(me({ quotaBytes: null, usedBytes: 100 * GB }), none)).toBeNull();
  });

  it('is amber at warning, with both amounts, and can be closed', () => {
    const b = bannerFor(me({ usedBytes: 4939212390, state: 'warning' }), none);
    expect(b).toEqual({
      tone: 'amber',
      scope: 'person',
      closable: true,
      text: 'You have used 4.6 GB of your 5 GB. Delete files you no longer need, or ask an administrator for more space.',
    });
  });

  it('stays closed for 24 hours in this browser, then comes back', () => {
    const warning = me({ usedBytes: 4939212390, state: 'warning' });
    expect(BANNER_HIDDEN_FOR_MS).toBe(24 * HOUR);
    expect(bannerFor(warning, { ...none, dismissedAt: NOW - HOUR })).toBeNull();
    expect(bannerFor(warning, { ...none, dismissedAt: NOW - 24 * HOUR + 1 })).toBeNull();
    expect(bannerFor(warning, { ...none, dismissedAt: NOW - 24 * HOUR - 1 })?.tone).toBe('amber');
  });

  it('is red at full, cannot be closed, and ignores an earlier close', () => {
    const full = me({ usedBytes: FIVE_GB, state: 'full' });
    const expected = { tone: 'red', scope: 'person', closable: false, text: 'Your storage is full, so new files cannot be uploaded.' };
    expect(bannerFor(full, none)).toEqual(expected);
    expect(bannerFor(full, { ...none, dismissedAt: NOW - HOUR })).toEqual(expected);
  });

  it("shows everybody the organization's red banner when the organization is full, whoever has room", () => {
    const orgFull = me({ usedBytes: GB, orgState: 'full', orgQuotaBytes: 500 * GB });
    const expected = {
      tone: 'red',
      scope: 'organization',
      closable: false,
      text: 'Your organization has used all of its 500 GB of storage, so new files cannot be uploaded. Ask an administrator.',
    };
    expect(bannerFor(orgFull, none)).toEqual(expected);
    // The organization being full wins over the person being full.
    expect(bannerFor({ ...orgFull, usedBytes: FIVE_GB, state: 'full' }, none)).toEqual(expected);
    expect(bannerFor(orgFull, { ...none, canManage: true, orgUsedBytes: 500 * GB })).toEqual(expected);
  });

  it('warns only storage managers when the organization is at 90%', () => {
    const orgWarning = me({ orgState: 'warning', orgQuotaBytes: 500 * GB });
    expect(bannerFor(orgWarning, none)).toBeNull();
    const b = bannerFor(orgWarning, { ...none, canManage: true, orgUsedBytes: 460 * GB });
    expect(b).toEqual({
      tone: 'amber',
      scope: 'organization',
      closable: true,
      text: 'Your organization has used 460 GB of its 500 GB. Delete files you no longer need, or raise its limit.',
    });
    expect(bannerFor(orgWarning, { canManage: true, orgUsedBytes: 460 * GB, dismissedAt: NOW - HOUR, now: NOW })).toBeNull();
  });

  it("puts a person's red banner before the organization's amber one", () => {
    const b = bannerFor(me({ usedBytes: FIVE_GB, state: 'full', orgState: 'warning', orgQuotaBytes: 500 * GB }), {
      ...none,
      canManage: true,
      orgUsedBytes: 460 * GB,
    });
    expect(b?.tone).toBe('red');
    expect(b?.scope).toBe('person');
  });

  it('goes away once the person is back under the quota (Q-47)', () => {
    expect(bannerFor(me({ usedBytes: FIVE_GB, state: 'full' }), none)?.tone).toBe('red');
    expect(bannerFor(me({ usedBytes: GB, state: 'ok' }), none)).toBeNull();
  });
});
