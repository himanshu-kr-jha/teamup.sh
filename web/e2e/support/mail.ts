import { connect } from 'node:net';
import { expect } from '@playwright/test';
import type { Api } from './api';
import { apiAs, ensureMember, sql } from './meetings';
import { PASSWORD } from './people';

// What the TeamUp Mail specs share: the domain they prove, the person who may
// turn mailboxes on, mail delivered to the test engine over SMTP as a server
// outside would, and clearing the engine again so that mailboxes can be turned
// off (which is allowed only while no mailbox holds mail).

const FAKEDNS = process.env.E2E_FAKEDNS_API ?? 'http://127.0.0.1:55477';
// The server under test's mail host name and public address (web/e2e/run.sh).
export const MAIL_HOST = 'mail.e2e.test';
export const PUBLIC_IP = '192.0.2.10';

export const MAIL_ADMIN = { key: 'mia-mailadmin', name: 'Mia Mailadmin', email: 'mia.mailadmin@e2e.test', password: PASSWORD };

export async function dns(record: { type: string; name: string; values?: string[]; parts?: string[] }) {
  const res = await fetch(`${FAKEDNS}/records`, { method: 'POST', body: JSON.stringify(record) });
  if (!res.ok) throw new Error(`fakedns: ${res.status} ${await res.text()}`);
}

export interface Domain {
  id: string;
  name: string;
  primary: boolean;
  verified: boolean;
  verifyName: string;
  verifyValue: string;
  checks: Array<{ record: string; state: string; expected: string }>;
}

export async function ours(api: Api, domain: string): Promise<Domain> {
  const { domains } = await api.get<{ domains: Domain[] }>('/mail/admin/domains');
  const d = domains.find((x) => x.name === domain);
  if (!d) throw new Error(`${domain} is not listed`);
  return d;
}

/** Signs in the person who manages mail: Mia Mailadmin, through a role of her own and nothing else. */
export async function mailAdmin(): Promise<Api> {
  const miaId = await ensureMember(MAIL_ADMIN);
  const owner = await apiAs('owner');
  try {
    const { roles } = await owner.get<{ roles: Array<{ id: string; name: string }> }>('/roles');
    let role = roles.find((r) => r.name === 'Mailroom');
    if (!role) role = await owner.post('/roles', { name: 'Mailroom', permissions: ['mail.manage'] });
    await owner.call('post', `/users/${miaId}/roles`, { roleId: role!.id }, [200, 201, 204, 409]);
  } finally {
    await owner.dispose();
  }
  return apiAs(MAIL_ADMIN);
}

/** Adds the domain, proves it, publishes every record the checks expect and checks again until they are green. */
export async function provenDomain(api: Api, domain: string) {
  const added = await api.post<Domain>('/mail/admin/domains', { name: domain });
  await dns({ type: 'TXT', name: added.verifyName, values: [added.verifyValue] });
  await api.post(`/mail/admin/domains/${added.id}/verify`);
  if (!(await ours(api, domain)).primary) await api.put(`/mail/admin/domains/${added.id}/primary`, {});

  // The DKIM keys are the engine's, so its check carries them once the engine has the domain.
  let dkim = '';
  await expect
    .poll(async () => (dkim = (await ours(api, domain)).checks.find((c) => c.record === 'dkim')?.expected ?? ''), { timeout: 30_000 })
    .not.toBe('');
  await dns({ type: 'A', name: MAIL_HOST, values: [PUBLIC_IP] });
  await dns({ type: 'PTR', name: PUBLIC_IP, values: [MAIL_HOST] });
  await dns({ type: 'TXT', name: domain, values: [`v=spf1 ip4:${PUBLIC_IP} ~all`] });
  await dns({ type: 'TXT', name: `_dmarc.${domain}`, values: ['v=DMARC1; p=quarantine'] });
  for (const line of dkim.split('\n')) {
    const m = /^TXT (\S+) = (.+)$/.exec(line.trim());
    if (!m) throw new Error(`a DKIM line the spec cannot read: ${line}`);
    const value = m[2];
    await dns({ type: 'TXT', name: m[1], parts: value.length > 255 ? [value.slice(0, 255), value.slice(255)] : [value] });
  }
  // Check again waits 10 seconds after the last check (the verify was one).
  await expect
    .poll(
      async () => {
        const status = await api.status('post', `/mail/admin/domains/${added.id}/check`);
        if (status !== 200) return 'waiting';
        const d = await ours(api, domain);
        return ['verify', 'host', 'ptr', 'spf', 'dkim', 'dmarc']
          .map((r) => `${r}:${d.checks.find((c) => c.record === r)?.state}`)
          .join(' ');
      },
      { timeout: 60_000, intervals: [2_000, 5_000, 11_000] }
    )
    .toBe('verify:ok host:ok ptr:ok spf:ok dkim:ok dmarc:ok');
}

// ---------------------------------------------------------------------------
// Delivering mail, as a server outside would.

export interface Outside {
  /** The sender's name, which is what TeamUp shows ("Message from <name>"). */
  name: string;
  address: string;
}

export interface Message {
  to: string;
  from?: Outside;
  subject: string;
  text: string;
  /** When given, the message is multipart/alternative with this as its HTML part. */
  html?: string;
  /** Files sent with the message; it is then multipart/mixed, the words first. */
  attachments?: Array<{ name: string; type: string; content: Buffer }>;
  /**
   * A calendar invitation or answer (iMIP, RFC 6047) as real clients send it: the words and a text/calendar part
   * with the method as alternatives, and the same calendar again as an invite.ics attachment, all multipart/mixed.
   */
  calendar?: { method: 'REQUEST' | 'REPLY' | 'CANCEL'; ics: string };
}

export const OUTSIDE: Outside = { name: 'Priya Outside', address: 'priya@outside.test' };

let counter = 0;

function wire(m: Message): string {
  const from = m.from ?? OUTSIDE;
  const id = `<${Date.now().toString(36)}.${(counter++).toString(36)}.${Math.random().toString(36).slice(2, 8)}@outside.test>`;
  const head = [
    `From: "${from.name}" <${from.address}>`,
    `To: ${m.to}`,
    `Subject: ${m.subject}`,
    `Date: ${new Date().toUTCString().replace('GMT', '+0000')}`,
    `Message-ID: ${id}`,
    'MIME-Version: 1.0',
    // The test engine's spam filter calls a message with this header ham, whatever the internet's DNS says of the sender.
    'X-Teamup-Test: ham',
  ];
  let body: string[];
  if (m.calendar) {
    const mixed = `m-${Math.random().toString(36).slice(2, 12)}`;
    const alt = `a-${Math.random().toString(36).slice(2, 12)}`;
    const ics = m.calendar.ics.replace(/\r?\n/g, '\r\n');
    const wrapped = Buffer.from(ics, 'utf8').toString('base64').replace(/(.{76})/g, '$1\r\n');
    head.push(`Content-Type: multipart/mixed; boundary="${mixed}"`);
    body = [
      `--${mixed}`,
      `Content-Type: multipart/alternative; boundary="${alt}"`,
      '',
      `--${alt}`,
      'Content-Type: text/plain; charset=utf-8',
      '',
      m.text,
      `--${alt}`,
      `Content-Type: text/calendar; charset=utf-8; method=${m.calendar.method}`,
      '',
      ics,
      `--${alt}--`,
      `--${mixed}`,
      `Content-Type: application/ics; name="invite.ics"`,
      'Content-Transfer-Encoding: base64',
      'Content-Disposition: attachment; filename="invite.ics"',
      '',
      wrapped,
      `--${mixed}--`,
    ];
  } else if (m.attachments?.length) {
    const boundary = `m-${Math.random().toString(36).slice(2, 12)}`;
    head.push(`Content-Type: multipart/mixed; boundary="${boundary}"`);
    body = [`--${boundary}`, 'Content-Type: text/plain; charset=utf-8', '', m.text];
    for (const a of m.attachments) {
      const wrapped = a.content.toString('base64').replace(/(.{76})/g, '$1\r\n');
      body.push(
        `--${boundary}`,
        `Content-Type: ${a.type}; name="${a.name}"`,
        'Content-Transfer-Encoding: base64',
        `Content-Disposition: attachment; filename="${a.name}"`,
        '',
        wrapped
      );
    }
    body.push(`--${boundary}--`);
  } else if (m.html) {
    const boundary = `b-${Math.random().toString(36).slice(2, 12)}`;
    head.push(`Content-Type: multipart/alternative; boundary="${boundary}"`);
    body = [
      `--${boundary}`,
      'Content-Type: text/plain; charset=utf-8',
      '',
      m.text,
      `--${boundary}`,
      'Content-Type: text/html; charset=utf-8',
      '',
      m.html,
      `--${boundary}--`,
    ];
  } else {
    head.push('Content-Type: text/plain; charset=utf-8');
    body = [m.text];
  }
  return [...head, '', ...body].join('\r\n') + '\r\n';
}

/** Speaks SMTP to the test engine's port 25 and answers the first refusal (a reply of 4xx or 5xx), or '' once the message is accepted. */
function smtp(from: string, to: string, data: string): Promise<string> {
  const port = Number(process.env.E2E_STALWART_SMTP_PORT);
  if (!port) throw new Error('E2E_STALWART_SMTP_PORT is not set; run through web/e2e/run-meetings.sh with the test services');
  const steps: Array<{ send: string | null; want: string }> = [
    { send: null, want: '220' },
    { send: 'EHLO mx.outside.test', want: '250' },
    { send: `MAIL FROM:<${from}>`, want: '250' },
    { send: `RCPT TO:<${to}>`, want: '250' },
    { send: 'DATA', want: '354' },
    // Lines that start with a dot are doubled (RFC 5321, 4.5.2); a line of one dot ends the data.
    { send: data.replace(/^\./gm, '..') + '.', want: '250' },
    { send: 'QUIT', want: '221' },
  ];
  return new Promise((resolve, reject) => {
    const socket = connect(port, '127.0.0.1');
    socket.setTimeout(20_000, () => socket.destroy(new Error('the test engine did not answer on its SMTP port')));
    socket.setEncoding('utf8');
    let step = 0;
    let buffer = '';
    let done = false;
    const finish = (refusal: string) => {
      if (done) return;
      done = true;
      socket.destroy();
      resolve(refusal);
    };
    socket.on('error', (e) => {
      if (!done) {
        done = true;
        reject(e);
      }
    });
    socket.on('close', () => finish(step >= steps.length ? '' : `the connection closed at step ${step}`));
    socket.on('data', (chunk: string) => {
      buffer += chunk;
      // A reply ends at a line whose fourth character is a space ("250 OK"), not a dash ("250-SIZE").
      for (;;) {
        const lines = buffer.split('\r\n');
        const partial = lines.pop() ?? ''; // the line still arriving
        const last = lines.findIndex((l) => /^\d{3} /.test(l));
        if (last < 0) return;
        const reply = lines.slice(0, last + 1).join('\n');
        buffer = [...lines.slice(last + 1), partial].join('\r\n');
        if (!reply.startsWith(steps[step].want)) return finish(reply);
        step++;
        if (step >= steps.length) return finish('');
        const next = steps[step].send;
        if (next !== null) socket.write(next + '\r\n');
      }
    });
  });
}

/** Hands one message to the engine as a server outside would, and answers the engine's refusal ('' when it took it). */
export function send(m: Message): Promise<string> {
  return smtp((m.from ?? OUTSIDE).address, m.to, wire(m));
}

/**
 * Delivers a message and waits until the engine takes it. A mailbox's account is made by the engine a moment
 * after mailboxes are turned on, and until it is there the address is refused, so a refusal is tried again.
 */
export async function deliver(m: Message): Promise<void> {
  await expect
    .poll(() => send(m), { message: `the engine takes mail for ${m.to}`, timeout: 45_000, intervals: [500, 1_000, 2_000] })
    .toBe('');
}

// ---------------------------------------------------------------------------
// Clearing the engine.

async function jmap(accountId: string, calls: Array<[string, Record<string, unknown>, string]>) {
  const url = process.env.TEAMUP_TEST_STALWART_URL;
  const secret = process.env.TEAMUP_TEST_STALWART_SECRET;
  if (!url || !secret) throw new Error('TEAMUP_TEST_STALWART_URL and TEAMUP_TEST_STALWART_SECRET are not set; run through the test services');
  const res = await fetch(`${url}/jmap/`, {
    method: 'POST',
    headers: { Authorization: `Basic ${Buffer.from(`teamup-engine:${secret}`).toString('base64')}`, 'Content-Type': 'application/json' },
    body: JSON.stringify({
      // Submission too, for Identity and EmailSubmission (submitAs).
      using: ['urn:ietf:params:jmap:core', 'urn:ietf:params:jmap:mail', 'urn:ietf:params:jmap:submission'],
      methodCalls: calls.map(([name, args, id]) => [name, { accountId, ...args }, id]),
    }),
  });
  if (!res.ok) throw new Error(`the engine answered ${res.status}: ${await res.text()}`);
  return (await res.json()) as { methodResponses: Array<[string, any, string]> };
}

const inList = (ids: string[]) => ids.map((id) => `'${id}'`).join(',');

/** The engine's account ids of these people's mailboxes, or of every mailbox (fewer until the outbox has made them). */
function engineIds(userIds?: string[]): string[] {
  const who = userIds ? `AND user_id IN (${inList(userIds)})` : '';
  const out = sql(`SELECT engine_id FROM mailboxes WHERE state <> 'closed' AND engine_id IS NOT NULL ${who}`);
  return out ? out.split('\n') : [];
}

/** Waits until the engine has an account for every one of these people. */
export async function mailboxesReady(userIds: string[]) {
  await expect.poll(() => engineIds(userIds).length, { message: 'the engine has made their accounts', timeout: 45_000 }).toBe(userIds.length);
}

/** Deletes every message in these people's mailboxes (everybody's when none are named), straight in the engine, so that a test starts from an empty Inbox. */
export async function clearMail(userIds?: string[]) {
  for (const accountId of engineIds(userIds)) {
    for (let round = 0; round < 10; round++) {
      const found = await jmap(accountId, [['Email/query', { limit: 200 }, 'q']]);
      const ids: string[] = found.methodResponses[0][1].ids ?? [];
      if (ids.length === 0) break;
      const done = await jmap(accountId, [['Email/set', { destroy: ids }, 'd']]);
      const kept = done.methodResponses[0][1].notDestroyed ?? {};
      if (Object.keys(kept).length > 0) throw new Error(`the engine kept messages: ${JSON.stringify(kept)}`);
    }
  }
}

/**
 * Turns mailboxes on for the organization. Mailboxes already on (a spec before this one in the same shard could
 * not turn them off) are fine: the people a spec needs get theirs either way, which mailboxesReady waits for.
 */
export async function turnMailboxesOn(admin: Api) {
  const res = await admin.ctx.post('/api/mail/admin/mailboxes/turn-on', { data: {} });
  if (res.ok()) return;
  const text = await res.text();
  if (res.status() === 409 && text.includes('already on')) return;
  throw new Error(`POST /mail/admin/mailboxes/turn-on -> ${res.status()} ${text}`);
}

/**
 * Leaves the server as other specs expect it: no mail, no mailboxes. Turning mailboxes off is refused while any
 * mailbox holds mail, by the engine's own count and by TeamUp's last measure of it (taken after each delivery,
 * and otherwise every hour), so the mail goes first and the stale measure is reset until the engine agrees.
 */
export async function turnMailboxesOff(admin: Api) {
  await clearMail();
  let off = false;
  for (const deadline = Date.now() + 45_000; !off && Date.now() < deadline; ) {
    sql(`UPDATE mail_usage SET bytes = 0`);
    off = (await admin.status('post', '/mail/admin/mailboxes/turn-off').catch(() => 0)) === 200;
    if (!off) await new Promise((r) => setTimeout(r, 1_000));
  }
  if (!off) {
    // Later specs must never run with mailboxes on (every person would sign in
    // with a work address), so they are turned off in the test database, and
    // the run says so.
    console.error('turnMailboxesOff: the route never answered 200; turning mailboxes off in the test database');
    sql(`
      UPDATE mail_addresses SET removed_at = COALESCE(removed_at, NOW()), released_at = NOW() WHERE released_at IS NULL AND mailbox_id IS NOT NULL;
      UPDATE mail_app_passwords SET revoked_at = NOW() WHERE revoked_at IS NULL;
      UPDATE mailboxes SET state = 'closed' WHERE state <> 'closed';
      UPDATE org_mail_settings SET mailboxes_on = FALSE`);
  }
  if (sql(`SELECT COALESCE(bool_or(mailboxes_on), FALSE) FROM org_mail_settings`) !== 'f') {
    throw new Error('turnMailboxesOff: mailboxes are still on');
  }
}

// ---------------------------------------------------------------------------
// Mail one person of this server sends another (stage 7).
//
// An invitation's change, and a guest's answer, count only when the engine
// vouches for the sender, and the test engine can vouch only for its own
// accounts (it scores mail from outside by real DNS, which a test domain has
// none of). So a test's organizer or guest is a person of the same server,
// whose calendar sends through the engine as their account.

function engineAuth() {
  const url = process.env.TEAMUP_TEST_STALWART_URL;
  const secret = process.env.TEAMUP_TEST_STALWART_SECRET;
  if (!url || !secret) throw new Error('TEAMUP_TEST_STALWART_URL and TEAMUP_TEST_STALWART_SECRET are not set; run through the test services');
  return { url, header: `Basic ${Buffer.from(`teamup-engine:${secret}`).toString('base64')}` };
}

/** Sends a message from a person's own mailbox, as their mail program would: into Sent, then out through their identity. */
export async function submitAs(userId: string, m: Message): Promise<void> {
  const from = (m.from ?? OUTSIDE).address;
  const [account] = engineIds([userId]);
  if (!account) throw new Error(`${userId} has no mailbox in the engine`);
  const { url, header } = engineAuth();
  const up = await fetch(`${url}/jmap/upload/${account}/`, { method: 'POST', headers: { Authorization: header, 'Content-Type': 'message/rfc822' }, body: wire(m) });
  if (!up.ok) throw new Error(`upload answered ${up.status}: ${await up.text()}`);
  const { blobId } = (await up.json()) as { blobId: string };
  const found = await jmap(account, [
    ['Mailbox/query', { filter: { role: 'sent' } }, 'm'],
    ['Identity/get', { ids: null }, 'i'],
  ]);
  const sent: string = found.methodResponses[0][1].ids[0];
  const identity = (found.methodResponses[1][1].list as Array<{ id: string; email: string }>).find((x) => x.email.toLowerCase() === from.toLowerCase());
  if (!identity) throw new Error(`${from} is not an identity of ${userId}`);
  const made = await jmap(account, [['Email/import', { emails: { e: { blobId, mailboxIds: { [sent]: true }, keywords: { $seen: true } } } }, 'e']]);
  const email = made.methodResponses[0][1].created?.e?.id;
  if (!email) throw new Error(`import answered ${JSON.stringify(made.methodResponses[0][1])}`);
  const sub = await jmap(account, [['EmailSubmission/set', { create: { s: { identityId: identity.id, emailId: email } } }, 's']]);
  if (!sub.methodResponses[0][1].created?.s) throw new Error(`submission answered ${JSON.stringify(sub.methodResponses[0][1])}`);
}

/** A message in a person's mailbox whose subject contains subject, as its whole text, or '' when there is none yet. */
export async function receivedBy(userId: string, subject: string): Promise<string> {
  const [account] = engineIds([userId]);
  if (!account) return '';
  const res = await jmap(account, [
    ['Email/query', { sort: [{ property: 'receivedAt', isAscending: false }], limit: 50 }, 'q'],
    ['Email/get', { '#ids': { resultOf: 'q', name: 'Email/query', path: '/ids' }, properties: ['subject', 'blobId'] }, 'g'],
  ]);
  const hit = (res.methodResponses[1][1].list as Array<{ subject: string; blobId: string }>).find((e) => e.subject?.includes(subject));
  if (!hit) return '';
  const { url, header } = engineAuth();
  const raw = await fetch(`${url}/jmap/download/${account}/${hit.blobId}/m.eml?accept=message/rfc822`, { headers: { Authorization: header } });
  return raw.ok ? raw.text() : '';
}

/** The text/calendar part of a whole message, decoded and unfolded. */
export function calendarIn(raw: string): string {
  for (const part of raw.split(/\r?\n--[^\r\n]+/)) {
    if (!/content-type:\s*text\/calendar/i.test(part)) continue;
    const [head, ...rest] = part.split(/\r?\n\r?\n/);
    const body = rest.join('\n\n');
    const text = /content-transfer-encoding:\s*base64/i.test(head) ? Buffer.from(body.replace(/\s+/g, ''), 'base64').toString('utf8') : body;
    return text.replace(/\r?\n[ \t]/g, '');
  }
  return '';
}
