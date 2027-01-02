// @vitest-environment happy-dom
import { act } from 'react';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { MemoryRouter, useLocation } from 'react-router-dom';
import { MailTab } from './MailTab';
import { byText, cleanup, click, render } from '../../feeds/testing';
import type { MailSettings } from './api';

const mailAdminApi = vi.hoisted(() => ({ settings: vi.fn(), domains: vi.fn() }));
vi.mock('./api', async (importOriginal) => ({ ...(await importOriginal<typeof import('./api')>()), mailAdminApi }));

const perms = vi.hoisted(() => ({ mail: true, mailAccess: true }));
vi.mock('@/features/auth/AuthProvider', () => ({ useAuth: () => ({ user: { id: 'u1' } }) }));
vi.mock('@/shared/permissions', async (importOriginal) => {
  const real = await importOriginal<typeof import('@/shared/permissions')>();
  return {
    ...real,
    can: (_user: unknown, perm: string) => (perm === real.PERMS.mail ? perms.mail : perm === real.PERMS.mailAccess ? perms.mailAccess : false),
  };
});

// Each card stands in as its own name: this test is about which page shows which cards.
const card = vi.hoisted(() => (name: string) => async () => {
  const { createElement } = await import('react');
  return () => createElement('div', { 'data-card': name });
});
vi.mock('./AccessCard', async () => ({ AccessCard: await card('access')() }));
vi.mock('./ExportCard', async () => ({ ExportCard: await card('export')() }));
vi.mock('./BimiCard', async () => ({ BimiCard: await card('bimi')() }));
vi.mock('./ImportOrgCard', async () => ({ ImportOrgCard: await card('import-org')() }));
vi.mock('./MailboxesCard', async () => ({ MailboxesCard: await card('mailboxes')() }));
vi.mock('./VirusScanningCard', async () => ({ VirusScanningCard: await card('virus')() }));
vi.mock('./SharedCards', async () => ({
  SharedInboxesCard: await card('shared')(),
  AliasesCard: await card('aliases')(),
  TeamAddressesCard: await card('team-addresses')(),
}));

const settings = (over: Partial<MailSettings> = {}): MailSettings => ({
  installed: true,
  mailboxesOn: true,
  noreplyOn: false,
  noreplyAddress: '',
  noreplyNeeds: [],
  mailboxesNeeds: [],
  addressPattern: 'first.last',
  dailySendLimit: 500,
  maxAttachmentBytes: 25 << 20,
  relay: { kind: 'none', host: '', port: 0, username: '', hasSecret: false },
  port25: { state: 'open', checkedAt: null },
  engine: { state: 'ok', pendingChanges: 0 },
  mailHostname: 'mail.example.com',
  ...over,
});

let where = '';
function Where() {
  where = useLocation().search;
  return null;
}

const open = (search = '?tab=mail') =>
  render(
    <MemoryRouter initialEntries={[`/organization${search}`]}>
      <MailTab />
      <Where />
    </MemoryRouter>
  );

const pages = () => Array.from(document.querySelectorAll('[aria-label="Mail sections"] [role="tab"]')).map((t) => t.textContent?.trim());
const shown = () => Array.from(document.querySelectorAll('[role="tabpanel"]:not([hidden]) [data-card]')).map((c) => c.getAttribute('data-card'));
const heading = () => document.querySelector('[role="tabpanel"]:not([hidden]) h2')?.textContent;

beforeEach(() => {
  perms.mail = true;
  perms.mailAccess = true;
  mailAdminApi.settings.mockReset().mockResolvedValue({ data: settings() });
  mailAdminApi.domains.mockReset().mockResolvedValue({ data: [] });
});
afterEach(cleanup);

describe('Organization, Mail, in sub-pages', () => {
  it('lists the sub-pages in the order drawn', async () => {
    await open();
    expect(pages()).toEqual(['Domains', 'Mailboxes', 'Shared inboxes', 'Access', 'Sending and limits', 'Export']);
  });

  it('opens on Domains, with its own heading, and nothing of the other pages but their cards at its end', async () => {
    await open();
    expect(heading()).toBe('Domains');
    expect(document.querySelector('[aria-label="Mail sections"] [aria-selected="true"]')?.textContent).toBe('Domains');
    expect(shown()).toEqual([]);
    expect(byText('[role="tabpanel"]:not([hidden]) > :not([aria-label="The rest of Mail"]) *', 'Sending')).toBeNull();
    expect(byText('[aria-label="The rest of Mail"] h3', 'Sending and limits')).not.toBeNull();
  });

  it('shows a sub-page when it is chosen, and keeps it in the address', async () => {
    await open();
    // A tab is chosen as the mouse goes down, as Radix has it.
    const tab = byText('[role="tab"]', 'Sending and limits')!;
    await act(async () => {
      tab.dispatchEvent(new MouseEvent('mousedown', { bubbles: true, button: 0 }));
    });
    await click(tab);
    expect(heading()).toBe('Sending and limits');
    expect(shown()).toEqual(['bimi', 'virus']);
    expect(where).toContain('mail=sending');
  });

  it('opens the sub-page the address names', async () => {
    await open('?tab=mail&mail=shared');
    expect(heading()).toBe('Shared inboxes');
    expect(shown()).toEqual(['shared', 'aliases', 'team-addresses']);
  });

  it('puts mailboxes and bringing mail from Google or Microsoft together', async () => {
    await open('?tab=mail&mail=mailboxes');
    expect(shown()).toEqual(['mailboxes', 'import-org']);
  });

  it('leaves out what needs mailboxes until they are on', async () => {
    mailAdminApi.settings.mockResolvedValue({ data: settings({ mailboxesOn: false }) });
    await open('?tab=mail&mail=shared');
    expect(pages()).toEqual(['Domains', 'Mailboxes', 'Sending and limits']);
    // A sub-page that is not there lands on the first.
    expect(heading()).toBe('Domains');
  });

  it('leaves out Access and Export for somebody who may not read mailboxes', async () => {
    perms.mailAccess = false;
    await open();
    expect(pages()).toEqual(['Domains', 'Mailboxes', 'Shared inboxes', 'Sending and limits']);
  });

  it('gives somebody who may only read mailboxes Access and Export alone', async () => {
    perms.mail = false;
    await open('?tab=mail&mail=export');
    expect(pages()).toEqual(['Access', 'Export']);
    expect(shown()).toEqual(['export']);
  });
});
