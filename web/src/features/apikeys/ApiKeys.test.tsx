// @vitest-environment happy-dom
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { ApiKeysSettings } from './ApiKeysSettings';
import { ApiKeysAdminTab } from './ApiKeysAdminTab';
import { byText, cleanup, click, render, settle } from '../feeds/testing';
import type { ApiKey } from './api';

const apiKeysApi = vi.hoisted(() => ({
  mine: vi.fn(),
  create: vi.fn(),
  revoke: vi.fn(),
  all: vi.fn(),
  settings: vi.fn(),
  setSettings: vi.fn(),
}));
vi.mock('./api', () => ({ apiKeysApi }));

const ok = <T,>(data: T) => Promise.resolve({ data });
const soon = new Date(Date.now() + 3 * 24 * 3600 * 1000).toISOString();
const key = (over: Partial<ApiKey> = {}): ApiKey => ({
  id: 'k1',
  name: 'Claude on my laptop',
  scope: 'write',
  hint: 'Qx7a',
  createdAt: '2026-12-01T10:00:00Z',
  expiresAt: '2099-03-01T00:00:00Z',
  lastUsedAt: '2026-12-24T10:00:00Z',
  lastUsedIp: '198.51.100.7',
  revokedAt: null,
  expired: false,
  expiringSoon: false,
  ...over,
});
const mine = (keys: ApiKey[], settings = { enabled: true, allowNever: true }) => ok({ keys, settings, max: 20 });

async function type(input: HTMLInputElement, value: string) {
  Object.getOwnPropertyDescriptor(HTMLInputElement.prototype, 'value')!.set!.call(input, value);
  input.dispatchEvent(new Event('input', { bubbles: true }));
  await settle();
}

beforeEach(() => Object.values(apiKeysApi).forEach((f) => f.mockReset()));
afterEach(cleanup);

describe('API keys in Settings', () => {
  it('lists keys by name, access, hint, expiry and last use, never the secret', async () => {
    apiKeysApi.mine.mockReturnValue(mine([key(), key({ id: 'k2', name: 'Old', scope: 'read', revokedAt: '2026-12-20T00:00:00Z' })]));
    const host = await render(<ApiKeysSettings />);
    const rows = host.querySelectorAll('[data-testid="api-key-row"]');
    expect(rows).toHaveLength(2);
    expect(rows[0].textContent).toContain('Claude on my laptop');
    expect(rows[0].textContent).toContain('Read and write');
    expect(rows[0].textContent).toContain('tuk_…Qx7a');
    expect(rows[0].textContent).toContain('from 198.51.100.7');
    expect(byText('button', 'Revoke', rows[0])).not.toBeNull();
    expect(rows[1].textContent).toContain('Read only');
    expect(rows[1].textContent).toContain('Revoked');
    expect(byText('button', 'Revoke', rows[1])).toBeNull();
  });

  it('warns about a key that expires within a week', async () => {
    apiKeysApi.mine.mockReturnValue(mine([key({ expiresAt: soon, expiringSoon: true })]));
    const host = await render(<ApiKeysSettings />);
    expect(host.querySelector('[data-testid="api-keys-expiring"]')?.textContent).toContain('Claude on my laptop expires within a week');
    expect(host.querySelector('[data-testid="api-key-status"]')?.className).toContain('text-warning');
  });

  it('makes a key, read-write for 90 days unless asked otherwise, and shows it once with the setup', async () => {
    apiKeysApi.mine.mockReturnValue(mine([]));
    apiKeysApi.create.mockReturnValue(ok({ key: key({ name: 'Cursor' }), secret: 'tuk_THESECRET' }));
    const host = await render(<ApiKeysSettings />);
    await click(byText('button', 'New key', host));
    expect(byText('button', 'Make key', document.body)?.hasAttribute('disabled')).toBe(true);
    await type(document.querySelector<HTMLInputElement>('[role="dialog"] input[type="text"], [role="dialog"] input:not([type])')!, '  Cursor ');
    await click(byText('button', 'Make key', document.body));
    expect(apiKeysApi.create).toHaveBeenCalledWith({ name: 'Cursor', scope: 'write', expiresInDays: 90 });
    expect(document.querySelector('[data-testid="api-key-secret"]')?.textContent).toBe('tuk_THESECRET');
    expect(document.body.textContent).toContain('It will not be shown again');
    expect(document.querySelector('[data-testid="api-key-snippet-claude"]')?.textContent).toContain(
      '--transport http teamup http://localhost:3000/api/mcp --header "Authorization: Bearer tuk_THESECRET"',
    );
  });

  it('offers Never only when the organization allows it', async () => {
    apiKeysApi.mine.mockReturnValue(mine([], { enabled: true, allowNever: false }));
    const host = await render(<ApiKeysSettings />);
    await click(byText('button', 'New key', host));
    const radios = Array.from(document.querySelectorAll<HTMLInputElement>('input[name="expiresInDays"]'));
    expect(radios).toHaveLength(4);
    expect(radios[3].disabled).toBe(true);
    expect(radios[1].checked).toBe(true);
  });

  it('says so when keys are turned off, and offers none', async () => {
    apiKeysApi.mine.mockReturnValue(mine([key()], { enabled: false, allowNever: true }));
    const host = await render(<ApiKeysSettings />);
    expect(host.querySelector('[data-testid="api-keys-off"]')?.textContent).toContain('turned off');
    expect(byText('button', 'New key', host)).toBeNull();
  });

  it('asks before revoking, then revokes', async () => {
    apiKeysApi.mine.mockReturnValue(mine([key()]));
    apiKeysApi.revoke.mockReturnValue(ok(null));
    const host = await render(<ApiKeysSettings />);
    await click(byText('button', 'Revoke', host));
    expect(document.body.textContent).toContain('stops working at once');
    await click(byText('[role="dialog"] button', 'Revoke', document.body));
    expect(apiKeysApi.revoke).toHaveBeenCalledWith('k1');
  });
});

describe('API keys in Admin', () => {
  it('shows the switches and everybody\u2019s keys with their owners', async () => {
    apiKeysApi.settings.mockReturnValue(ok({ enabled: true, allowNever: true }));
    apiKeysApi.all.mockReturnValue(ok({ keys: [key({ owner: { id: 'u2', name: 'Bea', email: 'bea@example.com', active: false } })] }));
    apiKeysApi.setSettings.mockReturnValue(ok({ enabled: false, allowNever: true }));
    const host = await render(<ApiKeysAdminTab />);
    expect(host.querySelector('[data-testid="api-key-owner"]')?.textContent).toContain('Bea');
    expect(host.querySelector('[data-testid="api-key-owner"]')?.textContent).toContain('can no longer sign in');
    await click(host.querySelector('#api-keys-enabled'));
    expect(apiKeysApi.setSettings).toHaveBeenCalledWith({ enabled: false, allowNever: true });
  });

  it('asks before giving keys that never expire a date, and says it will', async () => {
    apiKeysApi.settings.mockReturnValue(ok({ enabled: true, allowNever: true }));
    apiKeysApi.all.mockReturnValue(ok({ keys: [key({ expiresAt: null, owner: { id: 'u2', name: 'Bea', email: 'bea@example.com', active: true } })] }));
    apiKeysApi.setSettings.mockReturnValue(ok({ enabled: true, allowNever: false, keysGivenExpiry: 1 }));
    const host = await render(<ApiKeysAdminTab />);
    await click(host.querySelector('#api-keys-never'));
    expect(apiKeysApi.setSettings).not.toHaveBeenCalled();
    expect(document.body.textContent).toContain('will expire 90 days from now');
    await click(byText('[role="dialog"] button', 'Stop allowing them', document.body));
    expect(apiKeysApi.setSettings).toHaveBeenCalledWith({ enabled: true, allowNever: false });
  });
});
