import { describe, expect, it } from 'vitest';
import { itemAddress, type DriveGrant } from './api';
import { canChange, grantRows, linkSwitchLabel, roleLabel, sharedNotificationPath } from './sharing';

const grant = (over: Partial<DriveGrant>): DriveGrant => ({
  id: 'g',
  user: null,
  team: null,
  role: 'viewer',
  inherited: false,
  fromFolder: null,
  ...over,
});

describe('Drive sharing', () => {
  it('lists the item’s own people and teams first, then what comes from folders above', () => {
    const rows = grantRows([
      grant({ id: 'g1', user: { id: 'bee', name: 'Bee' }, role: 'editor', inherited: true, fromFolder: { id: 'f', name: 'Plans' } }),
      grant({ id: 'g2', team: { id: 'sales', name: 'Sales' } }),
      grant({ id: 'g3', user: { id: 'cid', name: 'Cid' } }),
    ]);
    expect(rows.map((r) => [r.name, r.kind, r.inherited, r.from])).toEqual([
      ['Sales', 'team', false, null],
      ['Cid', 'user', false, null],
      ['Bee', 'user', true, 'Plans'],
    ]);
    // The same person may be listed both on the item and from a folder: the keys differ.
    expect(new Set(rows.map((r) => r.key)).size).toBe(3);
  });

  it('says the link switch and the roles in plain words', () => {
    expect(linkSwitchLabel('Acme')).toBe('Anyone in Acme with the link can view');
    expect(roleLabel('viewer')).toBe('Viewer');
    expect(roleLabel('editor')).toBe('Editor');
    expect(roleLabel('owner')).toBe('Owner');
    expect(canChange('viewer')).toBe(false);
    expect(canChange('editor')).toBe(true);
    expect(canChange('owner')).toBe(true);
  });

  it('copies a folder’s and a file’s own address', () => {
    expect(itemAddress({ id: 'abc', kind: 'folder' }, 'https://teamup.example')).toBe('https://teamup.example/drive/folder/abc');
    expect(itemAddress({ id: 'abc', kind: 'file' }, 'https://teamup.example')).toBe('https://teamup.example/drive/f/abc');
  });

  it('opens a shared folder or file from its notification', () => {
    expect(sharedNotificationPath({ itemId: 'abc', itemKind: 'folder' })).toBe('/drive/folder/abc');
    expect(sharedNotificationPath({ itemId: 'abc', itemKind: 'file' })).toBe('/drive/f/abc');
    expect(sharedNotificationPath({})).toBeNull();
    expect(sharedNotificationPath(undefined)).toBeNull();
  });
});
