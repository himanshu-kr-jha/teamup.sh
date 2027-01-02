// @vitest-environment happy-dom
import { afterEach, describe, expect, it } from 'vitest';
import { MemoryRouter, useSearchParams } from 'react-router-dom';
import { cleanup, click, render } from '../feeds/testing';
import { screenWidth } from '../drive/testing';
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

  it('draws each section on a phone in a solid colour tile of its own, as the PhoneSettings board does', async () => {
    await shell('organization', 'members');
    const tile = (name: string) => link(name).querySelector('span')!.className;
    expect(tile('Notifications')).toContain('bg-tile-red');
    expect(tile('Notifications')).toContain('text-white');
    expect(tile('Appearance')).toContain('bg-tile-slate');
    expect(tile('Members')).toContain('bg-tile-teal');
    expect(tile('Meeting notes')).toContain('bg-tile-violet');
    // On a wider screen the list is plain again.
    expect(tile('Notifications')).toContain('md:bg-transparent');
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

  it('on a phone, does not load the hidden section while the list is showing', async () => {
    const real = window.matchMedia;
    screenWidth(360);
    try {
      await shell('organization', null);
      expect(document.body.textContent).not.toContain('section body');
      cleanup();
      await shell('organization', 'members');
      expect(document.body.textContent).toContain('section body');
    } finally {
      window.matchMedia = real;
    }
  });

  it('says a section’s current value on its row of the phone list, as the PhoneSettings board has it', async () => {
    await render(
      <MemoryRouter>
        <SettingsShell page="settings" tab={null} access={member} values={{ '/settings?tab=appearance': 'Dark' }}>
          <p>section body</p>
        </SettingsShell>
      </MemoryRouter>
    );
    const row = links().find((a) => a.getAttribute('href') === '/settings?tab=appearance')!;
    expect(row.querySelector('[data-testid="settings-value"]')?.textContent).toBe('Dark');
    expect(row.querySelector('[data-testid="settings-value"]')?.className).toContain('md:hidden');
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

  it('on a phone, moves the focus to the chosen section’s title, since the list it was in is gone', async () => {
    // What Tailwind's hidden does below md: the list is not drawn once a section is open.
    const style = document.createElement('style');
    style.textContent = '.hidden { display: none; }';
    document.head.appendChild(style);
    function Routed() {
      const [params] = useSearchParams();
      return (
        <SettingsShell page="settings" tab={params.get('tab')} access={admin}>
          <p>section body</p>
        </SettingsShell>
      );
    }
    try {
      await render(
        <MemoryRouter initialEntries={['/settings']}>
          <Routed />
        </MemoryRouter>
      );
      const security = link('Security');
      security.focus();
      await click(security);
      const h1 = document.querySelector('h1')!;
      expect(h1.textContent).toBe('Security');
      expect(document.activeElement).toBe(h1);
    } finally {
      style.remove();
    }
  });

  it('on a computer, leaves the focus in the list, where the next section is one key away', async () => {
    function Routed() {
      const [params] = useSearchParams();
      return (
        <SettingsShell page="settings" tab={params.get('tab')} access={admin}>
          <p>section body</p>
        </SettingsShell>
      );
    }
    await render(
      <MemoryRouter initialEntries={['/settings']}>
        <Routed />
      </MemoryRouter>
    );
    link('Security').focus();
    await click(link('Security'));
    expect(document.activeElement).toBe(link('Security'));
  });

  it('shows a member only their own account', async () => {
    await shell('settings', 'profile', member);
    expect(Array.from(nav().querySelectorAll('h2')).map((h) => h.textContent)).toEqual(['Your account']);
  });
});
