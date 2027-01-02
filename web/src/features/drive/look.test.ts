import { describe, expect, it } from 'vitest';
import type { DriveItem, DriveSharing } from './api';
import { accessSummary, activityWords, columnSort, countLabel, detailFacts, fileCountLabel, fileKind, firstSentence, KIND_TONE, nextSort, whenLong } from './look';

// The round-one look of Drive (ticket 11): the rules behind the table, its
// sortable columns, the phone cards and the details panel. Pure.

const item = (over: Partial<DriveItem> = {}): DriveItem => ({
  id: 'i1',
  kind: 'file',
  name: 'Release notes 2.14.pdf',
  parentId: 'f1',
  sizeBytes: 412 * 1024,
  contentType: 'application/pdf',
  ownerName: 'Mia Kapoor',
  updatedAt: '2026-12-30T09:12:00',
  updatedByName: 'Mia Kapoor',
  role: 'editor',
  shared: false,
  linkAccess: 'none',
  trashedAt: null,
  trashedByName: '',
  deletesOn: null,
  handedOverFromTeam: null,
  handedOverFrom: null,
  ...over,
});

describe('fileKind', () => {
  it('names the kind a row is drawn as, by what it is and its extension', () => {
    expect(fileKind({ kind: 'folder', name: 'Screenshots.pdf' })).toBe('folder');
    expect(fileKind({ kind: 'file', name: 'Release notes 2.14.pdf' })).toBe('pdf');
    expect(fileKind({ kind: 'file', name: 'shot.PNG' })).toBe('image');
    expect(fileKind({ kind: 'file', name: 'Demo walkthrough.mp4' })).toBe('video');
    expect(fileKind({ kind: 'file', name: 'voice.m4a' })).toBe('audio');
    expect(fileKind({ kind: 'file', name: 'Call checks.xlsx' })).toBe('sheet');
    expect(fileKind({ kind: 'file', name: 'people.csv' })).toBe('sheet');
    expect(fileKind({ kind: 'file', name: 'plan.docx' })).toBe('doc');
    expect(fileKind({ kind: 'file', name: 'bundle.zip' })).toBe('archive');
    expect(fileKind({ kind: 'file', name: 'deploy-2026-12-30.log' })).toBe('other');
    expect(fileKind({ kind: 'file', name: 'README' })).toBe('other');
  });

  it('draws every kind in the colour tokens, never a raw colour', () => {
    for (const tone of Object.values(KIND_TONE)) {
      expect(tone).not.toMatch(/(sky|red|violet|emerald|blue|green|purple|amber)-\d/);
      expect(tone).toMatch(/text-/);
    }
  });
});

describe('column sorting', () => {
  it('says which column the list is sorted by, and which way', () => {
    expect(columnSort('name-asc', 'name')).toBe('ascending');
    expect(columnSort('name-desc', 'name')).toBe('descending');
    expect(columnSort('name-asc', 'size')).toBe('none');
    expect(columnSort('modified-desc', 'modified')).toBe('descending');
    expect(columnSort('size-asc', 'size')).toBe('ascending');
  });

  it('turns the sorted column round, and starts another column the way people want it', () => {
    expect(nextSort('name-asc', 'name')).toBe('name-desc');
    expect(nextSort('name-desc', 'name')).toBe('name-asc');
    // Newest and largest first, the first time.
    expect(nextSort('name-asc', 'modified')).toBe('modified-desc');
    expect(nextSort('modified-desc', 'modified')).toBe('modified-asc');
    expect(nextSort('name-asc', 'size')).toBe('size-desc');
    expect(nextSort('size-desc', 'name')).toBe('name-asc');
  });
});

describe('countLabel', () => {
  it('counts one item and many', () => {
    expect(countLabel(0)).toBe('No items');
    expect(countLabel(1)).toBe('1 item');
    expect(countLabel(1234)).toBe('1,234 items');
  });
});

describe('whenLong', () => {
  const now = new Date('2026-12-30T18:00:00');
  it('says today and yesterday in words, with the time', () => {
    expect(whenLong('2026-12-30T09:12:00', now)).toBe('Today, 09:12');
    expect(whenLong('2026-12-29T22:05:00', now)).toBe('Yesterday, 22:05');
    expect(whenLong('2026-12-02T08:00:00', now)).toBe('2 Dec, 08:00');
    expect(whenLong('2025-12-02T08:00:00', now)).toBe('2 Dec 2025, 08:00');
    expect(whenLong('not a date', now)).toBe('');
  });
});

describe('detailFacts', () => {
  const now = new Date('2026-12-30T18:00:00');
  it('lists what the app knows of a file: owner, modified, size and where it is', () => {
    const facts = detailFacts(item(), [{ id: 'r', name: 'My files' }, { id: 'f1', name: 'Release 2.14' }], now);
    expect(facts).toEqual([
      { label: 'Owner', value: 'Mia Kapoor' },
      { label: 'Modified', value: 'Today, 09:12' },
      { label: 'Size', value: '412 KB' },
      { label: 'Location', value: 'My files / Release 2.14' },
    ]);
  });

  it('names who changed it last when that is not the owner', () => {
    const facts = detailFacts(item({ updatedByName: 'Alice Archer' }), [], now);
    expect(facts.find((f) => f.label === 'Modified')?.value).toBe('Today, 09:12 by Alice Archer');
  });

  it('gives a folder no size, and leaves out a place it does not know', () => {
    const facts = detailFacts(item({ kind: 'folder', name: 'Screenshots', sizeBytes: 0 }), [], now);
    expect(facts.map((f) => f.label)).toEqual(['Owner', 'Modified']);
  });
});

describe('detailFacts without an owner', () => {
  it('leaves the Owner line out rather than showing it blank', () => {
    const facts = detailFacts(item({ kind: 'folder', name: 'Platform', ownerName: '', updatedByName: '' }), []);
    expect(facts.map((f) => f.label)).not.toContain('Owner');
  });
});

describe('accessSummary', () => {
  const sharing = (over: Partial<DriveSharing> = {}): DriveSharing => ({
    owner: { id: 'u1', name: 'Mia Kapoor' },
    linkAccess: 'none',
    grants: [],
    ...over,
  });

  it('says only the owner has it when nothing is shared', () => {
    expect(accessSummary(sharing())).toEqual({ names: ['Mia Kapoor'], line: 'Only Mia Kapoor' });
  });

  it('names the people and teams, once each, and the link', () => {
    const s = sharing({
      linkAccess: 'viewer',
      grants: [
        { id: 'g1', user: null, team: { id: 't1', name: 'Platform team' }, role: 'viewer', inherited: false, fromFolder: null },
        { id: 'g2', user: { id: 'u2', name: 'Alice Archer' }, team: null, role: 'editor', inherited: true, fromFolder: { id: 'f', name: 'Release' } },
        { id: 'g3', user: { id: 'u2', name: 'Alice Archer' }, team: null, role: 'viewer', inherited: false, fromFolder: null },
      ],
    });
    expect(accessSummary(s)).toEqual({
      names: ['Mia Kapoor', 'Platform team', 'Alice Archer'],
      line: 'Mia Kapoor, Platform team and Alice Archer · Anyone with the link can view',
    });
  });

  it('says the link alone when only the link is on', () => {
    expect(accessSummary(sharing({ linkAccess: 'viewer' })).line).toBe('Mia Kapoor · Anyone with the link can view');
  });

  it('leaves out an owner with no name, as a team or organization folder has', () => {
    const s = sharing({
      owner: { id: '', name: '' },
      grants: [{ id: 'g1', user: { id: 'u2', name: 'Alice Archer' }, team: null, role: 'viewer', inherited: false, fromFolder: null }],
    });
    expect(accessSummary(s)).toEqual({ names: ['Alice Archer'], line: 'Only Alice Archer' });
  });

  it('says first that everyone in a team or the organization has it, when it is in their folder', () => {
    expect(accessSummary(sharing(), 'Everyone in Platform').line).toBe('Everyone in Platform · Mia Kapoor');
    expect(accessSummary(sharing({ owner: { id: '', name: '' } }), 'Everyone in the organization')).toEqual({
      names: [],
      line: 'Everyone in the organization',
    });
  });
});

describe('firstSentence', () => {
  it('splits what an empty place says into its heading and the rest', () => {
    expect(firstSentence('Nothing here yet. Upload files or drop them here.')).toEqual(['Nothing here yet.', 'Upload files or drop them here.']);
    expect(firstSentence('This folder is empty.')).toEqual(['This folder is empty.', '']);
    expect(firstSentence("Nothing in Platform's folder yet. Everybody on the team can add files here.")).toEqual([
      "Nothing in Platform's folder yet.",
      'Everybody on the team can add files here.',
    ]);
    expect(firstSentence('No files or folders called "a. b".')).toEqual(['No files or folders called "a. b".', '']);
  });
});

describe('folder counts and file activity (the boards)', () => {
  it('counts a folder\'s files as the table shows them', () => {
    expect(fileCountLabel(0)).toBe('No files');
    expect(fileCountLabel(1)).toBe('1 file');
    expect(fileCountLabel(14)).toBe('14 files');
  });
  it('says each line of activity by the first name, as the board does', () => {
    const at = '2026-12-30T09:14:00';
    expect(activityWords({ action: 'sent', actorName: 'Mia Kapoor', detail: '# release', at })).toBe('Mia sent it to # release');
    expect(activityWords({ action: 'opened', actorName: 'Alice Archer', detail: '', at })).toBe('Alice opened it');
    expect(activityWords({ action: 'renamed', actorName: 'Pat Lee', detail: 'notes.pdf', at })).toBe('Pat renamed it from notes.pdf');
    expect(activityWords({ action: 'moved', actorName: 'Pat Lee', detail: 'Release', at })).toBe('Pat moved it to Release');
    expect(activityWords({ action: 'uploaded', actorName: '', detail: '', at })).toBe('Somebody uploaded it');
    expect(activityWords({ action: 'shared', actorName: 'Pat Lee', detail: '', at }, 'Pat Lee')).toBe('You shared it');
  });
});
