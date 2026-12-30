import { describe, expect, it } from 'vitest';
import type { DnsCheck } from './checks';
import type { MailImport } from '../importForm';
import { connectionFormProblem, connectionKey, emptyConnectionForm, movingChecklist, startLabel } from './importOrg';

const check = (record: DnsCheck['record'], state: DnsCheck['state']): DnsCheck => ({
  record,
  state,
  expected: '',
  found: '',
  fix: '',
  checkedAt: '2026-12-29T09:00:00Z',
});

const imp = (state: MailImport['state'], source: MailImport['source'] = 'google_workspace'): MailImport => ({
  id: state + source,
  mailboxId: 'm',
  source,
  sourceAddress: 'asha@old.test',
  options: { trash: false, markRead: false },
  state,
  sentence: '',
  estimateCount: 0,
  estimateBytes: 0,
  found: 0,
  written: 0,
  duplicates: 0,
  tooLarge: 0,
  unreadable: 0,
  bytesWritten: 0,
  createdAt: '2026-12-29T09:00:00Z',
  mine: false,
});

describe('connectionFormProblem', () => {
  it('wants a name and the key file for Google', () => {
    const f = emptyConnectionForm('google_workspace');
    expect(connectionFormProblem(f)).toBe('Give the connection a name.');
    expect(connectionFormProblem({ ...f, label: 'Old Google' })).toBe('Choose the service account key file.');
    expect(connectionFormProblem({ ...f, label: 'Old Google', keyText: '{"installed":{}}' })).toBe(
      "That is not a service account's JSON key.",
    );
    const key = JSON.stringify({ type: 'service_account', client_email: 'a@b.iam.gserviceaccount.com', private_key: 'x' });
    expect(connectionFormProblem({ ...f, label: 'Old Google', keyText: key })).toBeNull();
    expect(connectionKey({ ...f, label: 'Old Google', keyText: key })).toEqual(JSON.parse(key));
  });

  it('wants the tenant, the application ID and a secret for Microsoft', () => {
    const f = { ...emptyConnectionForm('microsoft_365'), label: 'Old Microsoft' };
    expect(connectionFormProblem(f)).toBe('Copy the tenant ID from the app registration.');
    const tenantId = '11111111-2222-3333-4444-555555555555';
    expect(connectionFormProblem({ ...f, tenantId, clientId: 'nope' })).toBe('Copy the application (client) ID from the app registration.');
    const clientId = 'aaaaaaaa-bbbb-cccc-dddd-eeeeeeeeeeee';
    expect(connectionFormProblem({ ...f, tenantId, clientId })).toBe('Copy a client secret from Certificates and secrets.');
    expect(connectionFormProblem({ ...f, tenantId: 'contoso.onmicrosoft.com', clientId, clientSecret: 's' })).toBeNull();
    expect(connectionKey({ ...f, tenantId: ' contoso.onmicrosoft.com ', clientId, clientSecret: 's' })).toEqual({
      tenantId: 'contoso.onmicrosoft.com',
      clientId,
      clientSecret: 's',
    });
  });
});

describe('movingChecklist', () => {
  const green = [check('verify', 'ok'), check('spf', 'ok'), check('dkim', 'ok'), check('dmarc', 'ok'), check('mx', 'missing')];

  it('ticks the DNS step with every row but MX green, and MX only when it points here', () => {
    const steps = movingChecklist({ domainChecks: [green], connections: 0, imports: [] });
    expect(steps).toHaveLength(8);
    expect(steps[0].done).toBe(true);
    expect(steps[4].done).toBe(false);
    const red = movingChecklist({ domainChecks: [[...green, check('dkim', 'wrong')]], connections: 0, imports: [] });
    expect(red[0].done).toBe(false);
    expect(movingChecklist({ domainChecks: [], connections: 0, imports: [] })[0].done).toBe(false);
  });

  it('ticks the copy once every copy through a connection is done', () => {
    const running = movingChecklist({ domainChecks: [green], connections: 1, imports: [imp('done'), imp('running')] });
    expect(running[2].done).toBe(true);
    expect(running[3].done).toBe(false);
    const done = movingChecklist({ domainChecks: [green], connections: 1, imports: [imp('done'), imp('done', 'microsoft_365'), imp('running', 'imap')] });
    expect(done[3].done).toBe(true);
    expect(done[1].done).toBeNull();
  });
});

describe('startLabel', () => {
  it('counts the people', () => {
    expect(startLabel(1)).toBe('Start for 1 person');
    expect(startLabel(12)).toBe('Start for 12 people');
  });
});
