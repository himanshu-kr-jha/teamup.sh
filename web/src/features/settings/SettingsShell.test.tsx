// @vitest-environment happy-dom
import { afterEach, describe, expect, it } from 'vitest';
import { MemoryRouter } from 'react-router-dom';
import { cleanup, render } from '../feeds/testing';
import { SettingsActions, SettingsShell } from './SettingsShell';
import type { SettingsAccess } from './sections';

const admin: SettingsAccess = {
  mailbox: true,
  organization: true,
  settings: true,
  members: true,
  leave: true,
  storage: true,
  mail: true,
  notes: true,
  feeds: true,
  apiKeys: true,
};
const member: SettingsAccess = { ...admin, mailbox: false, organization: false };

async function shell(page: 'settings' | 'organization', tab: string | null, access = admin) {
  return render(
    <MemoryRouter>
      <SettingsShell page={page} tab={tab} access={access} user={{ name: 'Ada Lovelace' }}>
        <p>section body</p>
      </SettingsShell>
    </MemoryRouter>
  );
}

const nav = () => document.querySelector('nav[aria-label="Settings sections"]')!;
const links = () => Array.from(nav().querySelectorAll('a'));
const link = (name: string) => links().find((a) => a.textContent?.trim() === name)!;

afterEach(cleanup);

describe('SettingsShell', () => {
  it('lists every group with a heading, and each section as a link', async () => {
    await shell('organization', 'members');
    const headings = Array.from(nav().querySelectorAll('h2')).map((h) => h.textContent);
    expect(headings).toEqual(['Your account', 'People', 'Work', 'Workspace', 'Developers']);
    expect(link('Members').getAttribute('href')).toBe('/organization?tab=members');
    expect(link('Appearance').getAttribute('href')).toBe('/settings?tab=appearance');
  });

  it('marks the open section, and only that one, as the current page', async () => {
    await shell('organization', 'teams');
    expect(link('Teams').getAttribute('aria-current')).toBe('page');
    expect(links().filter((a) => a.getAttribute('aria-current') === 'page')).toHaveLength(1);
  });

  it('names the open section in the page heading, with what it is for', async () => {
    await shell('organization', 'leave');
    const h1 = document.querySelector('h1')!;
    expect(h1.textContent).toBe('Leave and holidays');
    // The section is a region named by its title, for screen readers and tests alike.
    const region = h1.closest('section')!;
    expect(region.getAttribute('aria-labelledby')).toBe(h1.id);
    expect(document.body.textContent).toContain('Leave types, allowances and the holidays everyone has.');
    expect(document.body.textContent).toContain('section body');
  });

  it('opens the first section of the page when none is asked for', async () => {
    await shell('settings', null);
    expect(document.querySelector('h1')!.textContent).toBe('Profile');
    expect(link('Profile').getAttribute('aria-current')).toBe('page');
  });

  it('opens the first section for an address it does not know, or one the person may not open', async () => {
    await shell('settings', 'mail', member);
    expect(document.querySelector('h1')!.textContent).toBe('Profile');
  });

  it('on a phone, shows the list until a section is chosen, then the section with a way back', async () => {
    await shell('settings', null);
    const root = document.querySelector('[data-settings-shell]')!;
    expect(root.getAttribute('data-chosen')).toBe('false');
    cleanup();
    await shell('settings', 'security');
    expect(document.querySelector('[data-settings-shell]')!.getAttribute('data-chosen')).toBe('true');
    const back = Array.from(document.querySelectorAll('a')).find((a) => a.textContent?.includes('All settings'))!;
    expect(back.getAttribute('href')).toBe('/settings');
  });

  it('puts a section’s own buttons in the page header, beside its title', async () => {
    await render(
      <MemoryRouter>
        <SettingsShell page="organization" tab="members" access={admin}>
          <SettingsActions>
            <button type="button">Add member</button>
          </SettingsActions>
        </SettingsShell>
      </MemoryRouter>
    );
    const header = document.querySelector('header')!;
    expect(header.querySelector('h1')!.textContent).toBe('Members');
    expect(header.textContent).toContain('Add member');
  });

  it('shows a member only their own account', async () => {
    await shell('settings', 'profile', member);
    expect(Array.from(nav().querySelectorAll('h2')).map((h) => h.textContent)).toEqual(['Your account']);
  });
});
