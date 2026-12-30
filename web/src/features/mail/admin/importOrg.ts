import type { DnsCheck } from './checks';
import type { MailImport } from '../importForm';

/** The organization's old provider. */
export type Provider = 'google_workspace' | 'microsoft_365';

export const PROVIDER_NAMES: Record<Provider, string> = {
  google_workspace: 'Google Workspace',
  microsoft_365: 'Microsoft 365',
};

/** A connection as GET /mail/import/connections gives it; never its key. */
export interface ImportConnection {
  id: string;
  provider: Provider;
  label: string;
  createdAt: string;
  checkedAt?: string;
  checkError?: string;
  imports: number;
  live: number;
  lastImportEndedAt?: string;
  /** The copies through it ended 30 days ago: time to remove it. */
  remind: boolean;
}

/** What a connection's Test found. */
export interface ConnectionCheck {
  ok: boolean;
  error?: string;
  folders: { name: string; count: number }[];
  count: number;
  bytes: number;
}

/** A row of the people table, with the default match for their old address. */
export interface ImportPerson {
  userId: string;
  name: string;
  mailboxId: string;
  address: string;
  suggested: string;
  others: string[];
}

export interface ConnectionForm {
  provider: Provider;
  label: string;
  /** The service account key file's text (Google). */
  keyText: string;
  tenantId: string;
  clientId: string;
  clientSecret: string;
}

export function emptyConnectionForm(provider: Provider): ConnectionForm {
  return { provider, label: '', keyText: '', tenantId: '', clientId: '', clientSecret: '' };
}

const GUID = /^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$/i;
const TENANT_DOMAIN = /^[a-z0-9](?:[a-z0-9-]{0,62}\.)+[a-z0-9-]{2,63}$/i;

function parseKey(text: string): Record<string, unknown> | null {
  try {
    const v: unknown = JSON.parse(text);
    return v && typeof v === 'object' && !Array.isArray(v) ? (v as Record<string, unknown>) : null;
  } catch {
    return null;
  }
}

/** What is missing from the add-connection form, in the screen's words; null when it is whole. */
export function connectionFormProblem(f: ConnectionForm): string | null {
  if (f.label.trim() === '') return 'Give the connection a name.';
  if (f.provider === 'google_workspace') {
    if (f.keyText.trim() === '') return 'Choose the service account key file.';
    const key = parseKey(f.keyText);
    if (!key || key.type !== 'service_account' || typeof key.client_email !== 'string' || typeof key.private_key !== 'string') {
      return "That is not a service account's JSON key.";
    }
    return null;
  }
  const tenant = f.tenantId.trim();
  if (!GUID.test(tenant) && !TENANT_DOMAIN.test(tenant)) return 'Copy the tenant ID from the app registration.';
  if (!GUID.test(f.clientId.trim())) return 'Copy the application (client) ID from the app registration.';
  if (f.clientSecret.trim() === '') return 'Copy a client secret from Certificates and secrets.';
  return null;
}

/** The key the server is sent for a whole form. */
export function connectionKey(f: ConnectionForm): unknown {
  if (f.provider === 'google_workspace') return parseKey(f.keyText);
  return { tenantId: f.tenantId.trim(), clientId: f.clientId.trim(), clientSecret: f.clientSecret.trim() };
}

/** "Start for 12 people". */
export function startLabel(n: number): string {
  return `Start for ${n} ${n === 1 ? 'person' : 'people'}`;
}

/** Whether an import reads through the organization's connection. */
export function throughConnection(im: Pick<MailImport, 'source'>): boolean {
  return im.source === 'google_workspace' || im.source === 'microsoft_365';
}

/** One step of "Moving to TeamUp Mail"; done is null where TeamUp cannot check it. */
export interface ChecklistStep {
  title: string;
  detail: string;
  done: boolean | null;
}

/**
 * The coming checklist (the spec's "Catch up and the move"), each step with
 * a live check where TeamUp can make one: DNS from the domains' checks, the
 * copy from the imports through the connections.
 */
export function movingChecklist(input: { domainChecks: DnsCheck[][]; connections: number; imports: MailImport[] }): ChecklistStep[] {
  const { domainChecks, connections } = input;
  const copies = input.imports.filter(throughConnection);
  const allBut = (skip: string[]) =>
    domainChecks.length > 0 && domainChecks.every((cs) => cs.filter((c) => !skip.includes(c.record)).every((c) => c.state === 'ok'));
  const mxHere = domainChecks.length > 0 && domainChecks.every((cs) => cs.some((c) => c.record === 'mx' && c.state === 'ok'));
  return [
    {
      title: "Make everybody's mailbox and check the DNS",
      detail: 'Every DNS row but MX is green on each domain above.',
      done: allBut(['mx', 'bimi']),
    },
    {
      title: 'Keep the old subscription running',
      detail: 'For the whole move and a month after. TeamUp deletes nothing in the old account.',
      done: null,
    },
    {
      title: 'Connect the old provider and start the copy',
      detail: 'For a large Gmail mailbox, a Takeout file first and the copy after is faster.',
      done: connections > 0 && copies.length > 0,
    },
    {
      title: 'Wait until every copy is done, then lower the MX TTL',
      detail: "Lower the MX record's TTL a day before the switch.",
      done: copies.length > 0 && copies.every((im) => im.state === 'done'),
    },
    {
      title: 'Switch MX to TeamUp',
      detail: 'Mail starts arriving in TeamUp within the old TTL.',
      done: mxHere,
    },
    {
      title: 'Press Catch up all',
      detail: 'About 24 hours after the switch, to bring what arrived at the old provider meanwhile.',
      done: null,
    },
    {
      title: "Move everybody's phones and mail apps",
      detail: 'Each person makes an app password for TeamUp Mail in Settings.',
      done: null,
    },
    {
      title: 'After a month, cancel the old subscription',
      detail: 'Remove the connection here, then delete the service account or the app registration on the old side.',
      done: null,
    },
  ];
}
