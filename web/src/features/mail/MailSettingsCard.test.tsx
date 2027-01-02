// @vitest-environment happy-dom
import { act } from 'react';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { MailSettingsCard } from './MailSettingsCard';
import { byText, cleanup, click, render, settle } from '../feeds/testing';
import type { MailMeOn } from './api';
import type { OutOfOffice } from './outOfOffice';

const mailApi = vi.hoisted(() => ({
  outOfOffice: vi.fn(),
  setOutOfOffice: vi.fn(),
  makeAppPassword: vi.fn(),
  revokeAppPassword: vi.fn(),
}));
const mailReadApi = vi.hoisted(() => ({
  signature: vi.fn(),
  setSignature: vi.fn(),
}));
vi.mock('./api', async (importOriginal) => ({ ...(await importOriginal<typeof import('./api')>()), mailApi }));
vi.mock('./readApi', async (importOriginal) => ({ ...(await importOriginal<typeof import('./readApi')>()), mailReadApi }));
vi.mock('@/features/storage/api', () => ({ useStorageMe: () => ({ data: { quotaBytes: 10 * 1024 ** 3 } }) }));
vi.mock('./ImportCard', () => ({ ImportCard: () => <section><h2>Bring my old mail</h2></section> }));
vi.mock('./DownloadMailSection', () => ({ DownloadMailSection: () => <section aria-label="Download my mail" /> }));

const me: MailMeOn = {
  on: true,
  addresses: [
    { address: 'asha@example.com', kind: 'main' },
    { address: 'ap@example.com', kind: 'old' },
  ],
  mailbox: { id: 'mb1', usedBytes: 1024 },
  appPasswords: [{ id: 'p1', label: 'Phone', createdAt: '2026-12-12T10:00:00Z' }],
  connect: { imapHost: 'mail.example.com', imapPort: 993, smtpHost: 'mail.example.com', smtpPort: 465, smtpStartTlsPort: 587, username: 'asha@example.com' },
};

const reply: OutOfOffice = { on: false, source: null, startsOn: '2027-01-05', endsOn: '2027-01-09', subject: '', body: '' };

function type(el: Element | null, value: string) {
  if (!el) throw new Error('no field');
  const proto = el instanceof HTMLTextAreaElement ? HTMLTextAreaElement.prototype : HTMLInputElement.prototype;
  act(() => {
    Object.getOwnPropertyDescriptor(proto, 'value')!.set!.call(el, value);
    el.dispatchEvent(new Event('input', { bubbles: true }));
  });
}

const signatureBox = () => document.querySelector('[data-testid="mail-signature"] textarea') as HTMLTextAreaElement;
const replySwitch = () => document.querySelector('[role="switch"][aria-label="Automatic reply"], [data-testid="mail-ooo"] [role="switch"]') as HTMLElement;
const saveBar = () => document.querySelector('[data-testid="mail-save-bar"]');
const saveButton = () => byText('button', 'Save changes');

beforeEach(() => {
  Object.values(mailApi).forEach((f) => f.mockReset());
  Object.values(mailReadApi).forEach((f) => f.mockReset());
  mailReadApi.signature.mockResolvedValue('Asha');
  mailApi.outOfOffice.mockResolvedValue(reply);
  mailReadApi.setSignature.mockResolvedValue({});
  mailApi.setOutOfOffice.mockImplementation(async (o: OutOfOffice) => ({ ...o, source: 'manual' }));
});
afterEach(cleanup);

describe('Mail settings in sections', () => {
  it('shows each part as a section with its own heading, in the order drawn', async () => {
    await render(<MailSettingsCard me={me} />);
    // The page's own title, Mail, is the settings page's heading, so the parts come straight under it.
    const headings = Array.from(document.querySelectorAll('[data-testid="mail-card"] h2')).map((h) => h.textContent?.trim());
    expect(headings).toEqual(['Your addresses', 'Signature', 'Automatic reply', 'Mail apps', 'Bring my old mail', 'Download my mail']);
  });

  it('has no Save button of its own per part, and no save bar until something changes', async () => {
    await render(<MailSettingsCard me={me} />);
    expect(byText('button', 'Save signature')).toBeNull();
    expect(byText('button', 'Save')).toBeNull();
    expect(saveBar()).toBeNull();
  });
});

describe('One Save for the signature and the automatic reply', () => {
  it('shows the save bar naming what changed, and marks the section Not saved', async () => {
    await render(<MailSettingsCard me={me} />);
    type(signatureBox(), 'Asha Patel');
    await settle();
    expect(saveBar()?.textContent).toContain('Changes to Signature are not saved yet.');
    expect(document.querySelector('[data-testid="mail-signature"]')?.textContent).toContain('Not saved');
    await click(replySwitch());
    expect(saveBar()?.textContent).toContain('Changes to Signature and Automatic reply are not saved yet.');
  });

  it('saves only what changed, then the bar goes', async () => {
    await render(<MailSettingsCard me={me} />);
    type(signatureBox(), 'Asha Patel');
    await settle();
    await click(saveButton());
    await settle();
    expect(mailReadApi.setSignature).toHaveBeenCalledWith('Asha Patel');
    expect(mailApi.setOutOfOffice).not.toHaveBeenCalled();
    expect(saveBar()).toBeNull();
  });

  it('saves both together with the one button', async () => {
    await render(<MailSettingsCard me={me} />);
    type(signatureBox(), 'Asha Patel');
    await click(replySwitch());
    type(document.querySelector('[data-testid="mail-ooo"] input[name="subject"]'), 'Away');
    type(document.querySelector('[data-testid="mail-ooo"] textarea'), 'Back on Monday.');
    await settle();
    await click(saveButton());
    await settle();
    expect(mailReadApi.setSignature).toHaveBeenCalledTimes(1);
    expect(mailApi.setOutOfOffice).toHaveBeenCalledWith(expect.objectContaining({ on: true, subject: 'Away', body: 'Back on Monday.' }));
    expect(saveBar()).toBeNull();
  });

  it('Discard puts back what was saved', async () => {
    await render(<MailSettingsCard me={me} />);
    type(signatureBox(), 'Something else');
    await settle();
    await click(byText('button', 'Discard'));
    expect(signatureBox().value).toBe('Asha');
    expect(saveBar()).toBeNull();
  });

  it('keeps the typed text and the bar when saving fails, and says why in the section', async () => {
    mailReadApi.setSignature.mockRejectedValue({ isAxiosError: true, response: { status: 400, data: { error: 'Too long.' } } });
    await render(<MailSettingsCard me={me} />);
    type(signatureBox(), 'Asha Patel');
    await settle();
    await click(saveButton());
    await settle();
    expect(signatureBox().value).toBe('Asha Patel');
    expect(saveBar()).not.toBeNull();
    expect(document.querySelector('[data-testid="mail-signature"] [role="alert"]')?.textContent).toContain('Too long.');
  });

  it('will not save an automatic reply that is missing its words, and says which field', async () => {
    await render(<MailSettingsCard me={me} />);
    await click(replySwitch());
    await click(saveButton());
    expect(mailApi.setOutOfOffice).not.toHaveBeenCalled();
    expect(document.querySelector('[data-testid="mail-ooo"] [role="alert"]')?.textContent).toContain('Write a subject.');
  });
});

describe('Your addresses', () => {
  it('lists every address with a Copy button each, the main one marked', async () => {
    await render(<MailSettingsCard me={me} />);
    const rows = document.querySelectorAll('[data-testid="mail-address"]');
    expect(rows).toHaveLength(2);
    expect(rows[0].textContent).toContain('Main');
    expect(rows[0].querySelector('button[aria-label="Copy asha@example.com"]')).not.toBeNull();
    expect(rows[1].querySelector('button[aria-label="Copy ap@example.com"]')).not.toBeNull();
  });
});
