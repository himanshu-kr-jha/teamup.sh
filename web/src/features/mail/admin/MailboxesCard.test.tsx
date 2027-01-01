// @vitest-environment happy-dom
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { MemoryRouter } from 'react-router-dom';
import { MailboxesCard } from './MailboxesCard';
import { byText, cleanup, click, render } from '../../feeds/testing';
import type { MailSettings } from './api';

const mailAdminApi = vi.hoisted(() => ({
  previewMailboxes: vi.fn(),
  turnOnMailboxes: vi.fn(),
  domains: vi.fn(),
  mailboxes: vi.fn(),
  setAddress: vi.fn(),
}));
vi.mock('./api', async (importOriginal) => ({ ...(await importOriginal<typeof import('./api')>()), mailAdminApi }));

const settings = (over: Partial<MailSettings> = {}): MailSettings => ({
  installed: true,
  mailboxesOn: false,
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

const turnOn = () => byText('button', 'Turn on mailboxes') as HTMLButtonElement | null;

beforeEach(() => Object.values(mailAdminApi).forEach((f) => f.mockReset()));
afterEach(cleanup);

// Found on the first real install (27 December 2026): "Turn on mailboxes" looked
// and was pressable while the card said "Needs: a proved domain".
describe('Turn on mailboxes', () => {
  it('is disabled, with what it needs as its description, until the server would take it', async () => {
    await render(<MailboxesCard settings={settings({ mailboxesNeeds: ['a proved domain'] })} />);
    const button = turnOn();
    expect(button).not.toBeNull();
    expect(button!.disabled).toBe(true);
    const described = button!.getAttribute('aria-describedby');
    expect(described).toBeTruthy();
    expect(document.getElementById(described!)?.textContent).toBe('Needs: a proved domain');
    await click(button);
    expect(mailAdminApi.previewMailboxes).not.toHaveBeenCalled();
  });

  it('may be pressed once nothing is missing', async () => {
    mailAdminApi.previewMailboxes.mockReturnValue(new Promise(() => undefined));
    await render(<MailboxesCard settings={settings()} />);
    const button = turnOn();
    expect(button!.disabled).toBe(false);
    expect(button!.getAttribute('aria-describedby')).toBeNull();
    await click(button);
    expect(mailAdminApi.previewMailboxes).toHaveBeenCalledTimes(1);
  });
});

// Stage 9: a person whose email is on TeamUp Mail needs an outside recovery
// email first. The card says who and where to fix it, and the preview may
// still be opened to see whose rows they are.
describe('Recovery emails outside TeamUp Mail', () => {
  it('lists each person who needs one with where to fix it, and lets the preview open', async () => {
    mailAdminApi.previewMailboxes.mockReturnValue(new Promise(() => undefined));
    await render(
      <MemoryRouter>
        <MailboxesCard
          settings={settings({
            mailboxesNeeds: ['a personal email for the owner outside example.com', 'a recovery email outside TeamUp Mail for Ravi Kumar'],
          })}
        />
      </MemoryRouter>
    );
    const list = document.querySelector('[data-testid="recovery-needs"]');
    expect(list?.textContent).toContain('The owner: ask them to use Change email under Settings, Profile.');
    expect(list?.textContent).toContain('Ravi Kumar: use Recovery email on their row under Members');
    const button = turnOn();
    expect(button!.disabled).toBe(false);
    await click(button);
    expect(mailAdminApi.previewMailboxes).toHaveBeenCalledTimes(1);
  });

  it('keeps the preview shut while anything else is missing', async () => {
    await render(
      <MemoryRouter>
        <MailboxesCard settings={settings({ mailboxesNeeds: ['DKIM', 'a recovery email outside TeamUp Mail for Ravi Kumar'] })} />
      </MemoryRouter>
    );
    expect(turnOn()!.disabled).toBe(true);
  });
});
