import { execFile } from 'node:child_process';
import { readFileSync } from 'node:fs';
import path from 'node:path';
import { fileURLToPath } from 'node:url';
import { expect } from '@playwright/test';
import type { Api } from './api';

const ROOT = path.resolve(path.dirname(fileURLToPath(import.meta.url)), '..', '..', '..');
const TESTDATA = path.join(ROOT, 'internal', 'feeds', 'testdata');
export const TEAMUP_NOTIFY = path.join(ROOT, 'scripts', 'teamup-notify');

/** One of the real-shaped payloads the Go reader tests use: the headers a tool sends and its body. */
export interface Fixture {
  headers: Record<string, string>;
  body: unknown;
}

export function fixture(name: string): Fixture {
  return JSON.parse(readFileSync(path.join(TESTDATA, `${name}.json`), 'utf8'));
}

export interface FeedFilters {
  failuresOnly: boolean;
  environments: string[];
  branches: string[];
  projects: string[];
}

export interface MadeFeed {
  feed: { id: string; name: string; urlHint: string; events: string[] };
  url: string;
  secret?: string;
}

/** Makes a feed through the API, as whoever `api` is signed in as. */
export function createFeed(
  api: Api,
  body: {
    name: string;
    destination?: { type: 'channel' | 'person' | 'team'; id: string };
    destinations?: Array<{ type: 'channel' | 'person' | 'team'; id: string; filters?: Partial<FeedFilters> }>;
    project?: string;
    events?: string[];
    source?: 'webhook' | 'gitlab' | 'github' | 'bitbucket';
    repositoryId?: string;
    dashboardUrl?: string;
  }
): Promise<MadeFeed> {
  return api.post<MadeFeed>('/feeds', body);
}

export interface HookAnswer {
  status: number;
  body: { id?: string; state?: string; duplicate?: boolean; error?: string };
}

/**
 * Posts to a feed's address the way a tool does: no session, no cookies, only
 * the URL and what the tool itself sends. Node's fetch, not the browser's.
 */
export async function postToHook(url: string, payload: Fixture | { body: unknown; headers?: Record<string, string> }): Promise<HookAnswer> {
  const headers = { 'Content-Type': 'application/json', ...(payload.headers ?? {}) };
  const res = await fetch(url, { method: 'POST', headers, body: JSON.stringify(payload.body) });
  const text = await res.text();
  let body: HookAnswer['body'];
  try {
    body = text ? JSON.parse(text) : {};
  } catch {
    body = { error: text };
  }
  return { status: res.status, body };
}

/** A CloudEvent fixture with its id replaced, so it is a new delivery to a feed that has seen the original. */
export function withCloudEventId(f: Fixture, id: string): Fixture {
  const headers = { ...f.headers };
  if (headers['Ce-Id'] !== undefined) headers['Ce-Id'] = id;
  const body = headers['Ce-Id'] !== undefined ? f.body : { ...(f.body as Record<string, unknown>), id };
  return { headers, body };
}

export interface NotifyRun {
  code: number;
  stdout: string;
  stderr: string;
}

/**
 * Runs scripts/teamup-notify as a deploy script on a VM would: the feed's URL in
 * the environment, and no config file of this machine's read by accident. The
 * server is named like a VM's unless the test names one, so this machine's own
 * name never shows on a card or in a screenshot.
 */
export function teamupNotify(args: string[], env: { url: string; secret?: string }): Promise<NotifyRun> {
  return new Promise((resolve) => {
    execFile(
      TEAMUP_NOTIFY,
      args.includes('--server') ? args : [...args, '--server', 'app-vm-1'],
      {
        env: {
          PATH: process.env.PATH ?? '/usr/bin:/bin',
          HOME: process.env.HOME ?? '/tmp',
          TEAMUP_NOTIFY_URL: env.url,
          ...(env.secret ? { TEAMUP_NOTIFY_SECRET: env.secret } : {}),
          TEAMUP_NOTIFY_CONFIG: '/dev/null',
        },
        timeout: 60_000,
      },
      (error, stdout, stderr) => {
        const code = error ? (typeof error.code === 'number' ? error.code : 1) : 0;
        resolve({ code, stdout, stderr });
      }
    );
  });
}

export interface BotMessage {
  id: string;
  kind: string;
  userId: string;
  userName: string;
  content: string;
  bot: { name: string; feedId: string | null };
  /** The first message of its change's thread, on a later event of that change. */
  replyTo?: string;
  replyCount?: number;
  card: { kind: string; event: string; status: string; title: string; project?: string; alert: boolean; [k: string]: unknown };
}

/**
 * The bot messages of a conversation's timeline, oldest first, as `api`'s person
 * reads them: the first message of each change's thread, and events of no change.
 */
export async function botMessages(api: Api, channelId: string): Promise<BotMessage[]> {
  const page = await api.get<{ messages: BotMessage[] }>(`/channels/${channelId}/messages`);
  return (page.messages ?? []).filter((m) => m.kind === 'bot');
}

/** A thread's first message and its replies, oldest first. */
export async function threadOf(api: Api, rootId: string): Promise<{ root: BotMessage; replies: BotMessage[] }> {
  return api.get<{ root: BotMessage; replies: BotMessage[] }>(`/messages/${rootId}/thread`);
}

/**
 * Every bot message of a conversation, the later events of a change in its
 * thread included: each thread's first message, then its replies.
 */
export async function feedMessages(api: Api, channelId: string): Promise<BotMessage[]> {
  const out: BotMessage[] = [];
  for (const m of await botMessages(api, channelId)) {
    out.push(m);
    if (!m.replyCount) continue;
    out.push(...(await threadOf(api, m.id)).replies.filter((r) => r.kind === 'bot'));
  }
  return out;
}

export interface FeedEventRecord {
  id: string;
  state: 'pending' | 'delivered' | 'skipped' | 'failed';
  lastError: string;
  test: boolean;
  card: { event: string };
}

/**
 * Waits for the worker to be done with an event: delivered, or failed. Once it
 * is, its message has been posted and any alert written, so what nobody was told
 * can be asserted without waiting on a clock.
 */
export async function waitForDelivery(api: Api, feedId: string, eventId: string): Promise<FeedEventRecord> {
  let found: FeedEventRecord | undefined;
  await expect
    .poll(
      async () => {
        const { events } = await api.get<{ events: FeedEventRecord[] }>(`/feeds/${feedId}/events`);
        found = events.find((e) => e.id === eventId);
        return found?.state ?? 'not listed';
      },
      { message: `event ${eventId} of feed ${feedId} to be delivered`, timeout: 30_000 }
    )
    .toBe('delivered');
  return found!;
}

export interface Notification {
  id: string;
  type: string;
  title: string;
  body: string;
  data: { kind?: string; channelId?: string; messageId?: string; url?: string } | null;
}

/** The feed alerts in `api`'s person's bell about one message. */
export async function feedAlertsAbout(api: Api, messageId: string): Promise<Notification[]> {
  const { notifications } = await api.get<{ notifications: Notification[] }>('/notifications?limit=200');
  return (notifications ?? []).filter((n) => n.type === 'feed.alert' && n.data?.messageId === messageId);
}

/** A person's own conversation with a feed, as their channel list has it. */
export async function feedConversation(api: Api, feedName: string): Promise<{ id: string; name: string } | undefined> {
  const { channels } = await api.get<{ channels: Array<{ id: string; type: string; name: string }> }>('/channels');
  return channels.find((c) => c.type === 'feed' && c.name === feedName);
}

/** A GitLab fixture with the secret token the feed was given, or none. */
export function withGitLabToken(f: Fixture, token: string | null): Fixture {
  const headers = { ...f.headers };
  if (token === null) delete headers['X-Gitlab-Token'];
  else headers['X-Gitlab-Token'] = token;
  return { headers, body: f.body };
}

const ISO_TIME = /^\d{4}-\d{2}-\d{2}T\d{2}:\d{2}:\d{2}(\.\d+)?(Z|[+-]\d{2}:\d{2})$/;

/**
 * A fixture as if it happened just now: every timestamp in its headers and body
 * moved by the same amount, so its latest one is the present second. A change's badge
 * follows its events in the order they happened, so a fixture recorded on
 * another day would otherwise come before events made during the test.
 */
export function happeningNow(f: Fixture): Fixture {
  const times: number[] = [];
  const walk = (v: unknown, fn: (s: string) => string): unknown => {
    if (typeof v === 'string') return ISO_TIME.test(v) ? fn(v) : v;
    if (Array.isArray(v)) return v.map((x) => walk(x, fn));
    if (v && typeof v === 'object') return Object.fromEntries(Object.entries(v).map(([k, x]) => [k, walk(x, fn)]));
    return v;
  };
  walk([f.headers, f.body], (s) => {
    times.push(Date.parse(s));
    return s;
  });
  if (times.length === 0) return f;
  // Whole seconds, as the tools write them, so an event sent in a later second sorts after it.
  const shift = Math.floor(Date.now() / 1000) * 1000 - Math.max(...times);
  const move = (s: string) => new Date(Date.parse(s) + shift).toISOString();
  return { headers: walk(f.headers, move) as Record<string, string>, body: walk(f.body, move) };
}
