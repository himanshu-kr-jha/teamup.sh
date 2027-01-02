import { describe, expect, it } from 'vitest';
import { findSection, settingsGroups, type SettingsAccess } from './sections';

const nobody: SettingsAccess = {
  mailbox: false,
  organization: false,
  settings: false,
  members: false,
  leave: false,
  storage: false,
  mail: false,
  notes: false,
  feeds: false,
  apiKeys: false,
};
const everything: SettingsAccess = Object.fromEntries(Object.keys(nobody).map((k) => [k, true])) as unknown as SettingsAccess;

const shape = (access: SettingsAccess) =>
  settingsGroups(access).map((g) => [g.label, g.items.map((i) => i.label)]);

describe('the Settings and Organization list', () => {
  it('gives a member only their own account', () => {
    expect(shape(nobody)).toEqual([
      ['Your account', ['Profile', 'Notifications', 'Security', 'Appearance', 'Storage', 'API keys']],
    ]);
  });

  it('adds Mail to your account only when you have a mailbox', () => {
    expect(shape({ ...nobody, mailbox: true })[0][1]).toEqual([
      'Profile',
      'Notifications',
      'Security',
      'Appearance',
      'Storage',
      'Mail',
      'API keys',
    ]);
  });

  it('gives an administrator every group, in the order drawn', () => {
    expect(shape(everything)).toEqual([
      ['Your account', ['Profile', 'Notifications', 'Security', 'Appearance', 'Storage', 'Mail', 'API keys']],
      ['People', ['Members', 'Roles', 'Teams']],
      ['Work', ['Projects', 'Leave and holidays', 'Calls', 'Meeting notes']],
      ['Workspace', ['Appearance and logo', 'Email', 'Storage for everyone', 'Mail for everyone']],
      ['Developers', ['Integrations', 'Feeds', 'API keys for everyone']],
      ['', ['Health check', 'System health']],
    ]);
  });

  it('gives somebody who only runs a team the people and projects, and nothing they cannot change', () => {
    expect(shape({ ...nobody, organization: true })).toEqual([
      ['Your account', ['Profile', 'Notifications', 'Security', 'Appearance', 'Storage', 'API keys']],
      ['People', ['Members', 'Roles', 'Teams']],
      ['Work', ['Projects']],
    ]);
  });

  it('keeps today’s addresses, so old links and bookmarks still land', () => {
    const all = settingsGroups(everything).flatMap((g) => g.items);
    expect(all.find((i) => i.label === 'Appearance')!.to).toBe('/settings?tab=appearance');
    expect(all.find((i) => i.label === 'Appearance and logo')!.to).toBe('/organization?tab=appearance');
    expect(all.find((i) => i.label === 'Leave and holidays')!.to).toBe('/organization?tab=leave');
    expect(all.find((i) => i.label === 'API keys for everyone')!.to).toBe('/organization?tab=api-keys');
    expect(all.find((i) => i.label === 'System health')!.to).toBe('/organization?tab=system');
  });

  it('finds the section a page and tab stand for', () => {
    expect(findSection(settingsGroups(everything), 'organization', 'members')?.label).toBe('Members');
    expect(findSection(settingsGroups(everything), 'settings', 'appearance')?.label).toBe('Appearance');
    expect(findSection(settingsGroups(nobody), 'settings', 'mail')).toBeUndefined();
  });
});
