import { mkdirSync, mkdtempSync, readFileSync, symlinkSync, writeFileSync } from 'node:fs';
import { spawnSync } from 'node:child_process';
import os from 'node:os';
import path from 'node:path';
import { fileURLToPath } from 'node:url';
import type { Page } from '@playwright/test';
import { expect, test } from './support/fixtures';
import { BASE_URL, type Api } from './support/api';
import { botMessages, createFeed, feedConversation, feedMessages } from './support/feeds';
import { apiAs } from './support/meetings';

// docs/FEEDS.md, run as written. Every code block after a `<!-- verify {...} -->`
// marker is run against the real server, in the guide's order, and the events
// it sends must become exactly the cards the marker names, in that state. So
// the guide's curl, teamup-notify, sample replays and scripts cannot drift from
// what the hook does. The second test takes the guide's screenshots; to
// refresh them, run this spec with E2E_FEEDS_GUIDE_SHOTS_DIR=../docs/images/feeds.
//
// A marker says which feed the block posts to, and how to run it:
//   prelude   bash defined before every bash block (send_sample)
//   config    the guide's /etc/teamup-notify.env, given to teamup-notify
//   lang      python: run with python3
//   run       run (a GitHub Actions step), script (a Tekton step): run that
//             YAML block's script; jenkins: its sh '...' commands; body: post
//             each webhook body of an Argo CD template
//   vars      what the tool fills in before it runs (Tekton, Argo CD)
//   env       what the tool has in the environment (GitHub Actions, Jenkins)
//   expect    [event, title, state?] of each event it sends, state delivered unless named
//   out       text the block must print
//   check     teamup-notify-download: it fetches the server's own teamup-notify

const ROOT = path.resolve(path.dirname(fileURLToPath(import.meta.url)), '..', '..');
const DOC = path.join(ROOT, 'docs', 'FEEDS.md');
const SHOTS = path.resolve(process.env.E2E_FEEDS_GUIDE_SHOTS_DIR ?? 'test-results/feeds-guide-shots');

interface Marker {
  prelude?: boolean;
  config?: boolean;
  feed?: string;
  expect?: Array<[string, string, string?]>;
  lang?: string;
  run?: 'run' | 'script' | 'jenkins' | 'body';
  env?: Record<string, string>;
  vars?: Record<string, string>;
  notify?: boolean;
  out?: string;
  check?: string;
}

interface Block {
  marker: Marker;
  lang: string;
  code: string;
  line: number;
}

/** The guide's marked code blocks, in order. */
function markedBlocks(): Block[] {
  const lines = readFileSync(DOC, 'utf8').split('\n');
  const out: Block[] = [];
  for (let i = 0; i < lines.length; i++) {
    const m = lines[i].match(/^<!-- verify (.*) -->$/);
    if (!m) continue;
    const fence = lines[i + 1]?.match(/^```(\w*)$/);
    if (!fence) throw new Error(`docs/FEEDS.md:${i + 1}: a verify marker must be followed by a code block`);
    const code: string[] = [];
    let j = i + 2;
    for (; j < lines.length && lines[j] !== '```'; j++) code.push(lines[j]);
    out.push({ marker: JSON.parse(m[1]) as Marker, lang: fence[1], code: code.join('\n') + '\n', line: i + 1 });
    i = j;
  }
  return out;
}

/** Each block of YAML under `key: |`, dedented. */
function yamlBlocks(code: string, key: string): string[] {
  const lines = code.split('\n');
  const found: string[] = [];
  for (let i = 0; i < lines.length; i++) {
    const m = lines[i].match(new RegExp(`^(\\s*)${key}: \\|\\s*$`));
    if (!m) continue;
    const body: string[] = [];
    let indent = -1;
    for (let j = i + 1; j < lines.length; j++) {
      const l = lines[j];
      if (l.trim() === '') {
        body.push('');
        continue;
      }
      const ind = l.length - l.trimStart().length;
      if (ind <= m[1].length) break;
      if (indent < 0) indent = ind;
      body.push(l.slice(indent));
    }
    found.push(body.join('\n').trimEnd() + '\n');
  }
  return found;
}

function fill(s: string, vars: Record<string, string> = {}) {
  for (const [k, v] of Object.entries(vars)) s = s.split(k).join(v);
  return s;
}

interface MadeFeed {
  id: string;
  url: string;
  secret?: string;
}

let owner: Api;
const feeds: Record<string, MadeFeed> = {};
let devteam = '';
let sandbox = '';
/** teamup-notify on PATH, as a VM that installed it has it. */
const bin = mkdtempSync(path.join(os.tmpdir(), 'feeds-guide-bin-'));
symlinkSync(path.join(ROOT, 'scripts', 'teamup-notify'), path.join(bin, 'teamup-notify'));

test.describe.configure({ mode: 'serial' });

test.beforeAll(async () => {
  owner = await apiAs('owner');
  const suffix = Date.now().toString(36).slice(-4);
  devteam = (await owner.post('/channels', { type: 'public', name: `devteam-${suffix}` })).id;
  sandbox = (await owner.post('/channels', { type: 'public', name: `feeds-test-${suffix}` })).id;
  const make = async (key: string, body: Record<string, unknown>) => {
    const made = await createFeed(owner, body as unknown as Parameters<typeof createFeed>[1]);
    feeds[key] = { id: made.feed.id, url: made.url, secret: made.secret };
  };
  const to = (id: string) => ({ type: 'channel', id });
  // #devteam: the story the screenshots show.
  await make('deploys', { name: 'Deploys', destination: to(devteam) });
  await make('tekton', { name: 'Tekton', destination: to(devteam) });
  await make('harbor', { name: 'Harbor', destination: to(devteam), verify: { mode: 'header' } });
  await make('gitlab', { name: 'GitLab', source: 'gitlab', destination: to(devteam) });
  // #feeds-test: everything else.
  await make('header', { name: 'Header test', destination: to(sandbox), verify: { mode: 'header', header: 'X-Feed-Token' } });
  await make('signed', { name: 'Signed test', destination: to(sandbox), verify: { mode: 'hmac' } });
  await make('harbordefault', { name: 'Harbor default', destination: to(sandbox) });
  await make('sandbox', { name: 'Scripts', destination: to(sandbox) });
  await make('prodfailures', {
    name: 'Production failures', destination: to(sandbox), filters: { failuresOnly: true, environments: ['production'] },
  });
  await make('personal', { name: 'Nightly e2e', destination: { type: 'person', id: owner.userId }, filters: { failuresOnly: true } });
});

test.afterAll(async () => {
  await owner?.dispose();
});

interface EventRecord {
  id: string;
  state: string;
  lastError: string;
  card: { event: string; title: string };
}

async function eventsOf(feedId: string): Promise<EventRecord[]> {
  return (await owner.get<{ events: EventRecord[] }>(`/feeds/${feedId}/events?limit=200`)).events;
}

/** The command that runs a block as the guide means it to be run. */
function commandFor(b: Block, prelude: string, work: string): [string, string[]] {
  const { marker } = b;
  if (b.lang === 'python') return ['python3', ['-I', '-c', b.code]];
  if (marker.run === 'run' || marker.run === 'script') {
    return ['bash', ['-euo', 'pipefail', '-c', fill(yamlBlocks(b.code, marker.run)[0], marker.vars)]];
  }
  if (marker.run === 'jenkins') {
    const steps = [...b.code.matchAll(/sh '([^']*)'/g)].map((m) => m[1]).filter((s) => s.startsWith('teamup-notify'));
    return ['bash', ['-c', steps.join('\n')]];
  }
  if (marker.run === 'body') {
    // Argo CD posts each template's body, filled in, to the service's url.
    const posts = yamlBlocks(b.code, 'body').map((body, i) => {
      writeFileSync(path.join(work, `body${i}.json`), fill(body, marker.vars));
      return `curl -sS -X POST "$FEED_URL" -H 'Content-Type: application/json' --data-binary @body${i}.json; echo`;
    });
    return ['bash', ['-c', posts.join('\n')]];
  }
  if (marker.check === 'teamup-notify-download') {
    // The block names the example's address; this server is the one to download from.
    return ['bash', ['-c', b.code.replace(/^export TEAMUP_URL=.*$/m, `export TEAMUP_URL=${BASE_URL}`)]];
  }
  return ['bash', ['-c', `${prelude}\n${b.code}`]];
}

test('every example of the feeds guide works as written', async () => {
  test.setTimeout(300_000);
  const blocks = markedBlocks();
  const prelude = blocks.filter((b) => b.marker.prelude).map((b) => b.code).join('\n');
  const config = blocks.find((b) => b.marker.config)?.code;
  expect(config, 'the guide has a teamup-notify.env block marked config').toBeTruthy();
  const failures: string[] = [];
  const delivered: string[] = [];

  for (const b of blocks) {
    if (b.marker.prelude || b.marker.config) continue;
    const at = `docs/FEEDS.md:${b.line}`;
    const feed = feeds[b.marker.feed ?? ''];
    if (!feed) {
      failures.push(`${at}: no feed named ${b.marker.feed}`);
      continue;
    }
    const before = new Set((await eventsOf(feed.id)).map((e) => e.id));
    const work = mkdtempSync(path.join(os.tmpdir(), 'feeds-guide-'));
    const conf = path.join(work, 'teamup-notify.env');
    writeFileSync(conf, config!.replace(/^TEAMUP_NOTIFY_URL=.*$/m, `TEAMUP_NOTIFY_URL=${feed.url}`));
    const [cmd, args] = commandFor(b, prelude, work);
    // Each example is its own action, a moment apart, as in real use: a change's
    // badge follows its events in the order they happened.
    await new Promise((resolve) => setTimeout(resolve, 1100));
    const r = spawnSync(cmd, args, {
      cwd: b.marker.check || b.marker.run === 'body' ? work : ROOT,
      env: {
        PATH: `${bin}:${process.env.PATH}`,
        HOME: work,
        FEED_URL: feed.url,
        FEED_SECRET: feed.secret ?? '',
        TEAMUP_NOTIFY_CONFIG: conf,
        ...(b.marker.env ?? {}),
      },
      encoding: 'utf8',
      timeout: 120_000,
    });
    const out = `${r.stdout}${r.stderr}`;
    if (r.status !== 0) failures.push(`${at}: exited ${r.status}: ${out}`);
    if (b.marker.out && !out.includes(b.marker.out)) failures.push(`${at}: printed ${JSON.stringify(out)}, not ${b.marker.out}`);
    if (b.marker.check === 'teamup-notify-download') {
      const fetched = readFileSync(path.join(work, 'teamup-notify'), 'utf8');
      if (fetched !== readFileSync(path.join(ROOT, 'scripts', 'teamup-notify'), 'utf8')) failures.push(`${at}: the server handed out another teamup-notify`);
      if (!out.includes('usage: teamup-notify EVENT [options]')) failures.push(`${at}: --help printed ${out}`);
    }

    const want = b.marker.expect ?? [];
    let got: EventRecord[] = [];
    try {
      await expect
        .poll(async () => {
          got = (await eventsOf(feed.id)).filter((e) => !before.has(e.id)).reverse();
          return got.length >= want.length && got.every((e) => e.state !== 'pending');
        }, { timeout: 30_000 })
        .toBe(true);
    } catch {
      failures.push(`${at}: events ${JSON.stringify(got.map((e) => [e.card.event, e.state, e.lastError]))}`);
    }
    if (got.length !== want.length) failures.push(`${at}: sent ${got.length} events, the guide says ${want.length}`);
    want.forEach(([event, title, state = 'delivered'], i) => {
      const e = got[i];
      if (e && (e.card.event !== event || e.card.title !== title || e.state !== state)) {
        failures.push(`${at}: event ${i + 1} is ${e.card.event} "${e.card.title}" ${e.state}, the guide says ${event} "${title}" ${state}`);
      }
      if (e?.state === 'delivered') delivered.push(`${e.card.event}|${e.card.title}`);
    });
  }

  // Each delivered event is a message where its feed posts.
  const posted = [...(await feedMessages(owner, devteam)), ...(await feedMessages(owner, sandbox))].map((m) => `${m.card.event}|${m.card.title}`);
  const inbox = await feedConversation(owner, 'Nightly e2e');
  if (inbox) posted.push(...(await botMessages(owner, inbox.id)).map((m) => `${m.card.event}|${m.card.title}`));
  for (const d of delivered) if (!posted.includes(d)) failures.push(`no message for ${d}`);

  // What section 3.8 says scripts/deploy.sh posts: its notify() for a booked deploy.
  const sb = feeds.sandbox;
  const before = new Set((await eventsOf(sb.id)).map((e) => e.id));
  const booked = spawnSync(path.join(ROOT, 'scripts', 'teamup-notify'), [
    'deploy.booked', '--project', 'teamup', '--env', 'production', '--server', 'teamup.example.com', '--version', '7f17d79',
    '--from', '45f6027', '--commit', '7f17d79', '--id', 'teamup-deploy-7f17d79-deploy.booked-1', '--timeout', '10', '--quiet',
    '--text', 'Booked for 20:00 Asia/Kolkata',
  ], { env: { PATH: process.env.PATH!, HOME: os.tmpdir(), TEAMUP_NOTIFY_CONFIG: '/dev/null', TEAMUP_NOTIFY_URL: sb.url }, encoding: 'utf8' });
  if (booked.status !== 0) failures.push(`deploy.sh's report: exited ${booked.status}: ${booked.stderr}`);
  await expect
    .poll(async () => (await eventsOf(sb.id)).filter((e) => !before.has(e.id)).map((e) => `${e.card.title}|${e.state}`))
    .toEqual(['Deploy booked 7f17d79 to production|delivered']);

  expect(failures, failures.join('\n')).toEqual([]);
});

const cardFor = (page: Page, event: string) => page.locator(`[data-testid="feed-card"][data-event="${event}"]`);

test('the feeds guide screenshots', async ({ as }) => {
  test.setTimeout(120_000);
  mkdirSync(SHOTS, { recursive: true });
  const page = (await as('owner', { theme: 'light', width: 1280, height: 800 })).page;
  const shot = async (name: string) => {
    await page.evaluate(() => document.fonts.ready);
    await page.waitForTimeout(400);
    await page.screenshot({ path: path.join(SHOTS, `${name}.png`) });
  };

  await page.goto(`/chat/${devteam}`);
  await expect(cardFor(page, 'push.done')).toBeVisible();
  await shot('channel-cards');

  // The 1.4.2 release: its deploy, then its rollback, build, image and scan in its thread.
  const release = page.locator('[data-message-id]').filter({ has: cardFor(page, 'deploy.done') }).first();
  await expect(release.getByTestId('feed-card-status')).toHaveText('Rolled back');
  await release.getByRole('button', { name: /^\d+ repl(y|ies)/ }).click();
  const thread = page.getByRole('complementary').filter({ has: page.getByRole('heading', { name: 'Thread', exact: true }) });
  await expect(thread).toBeVisible();
  await thread.locator('[data-testid="feed-card"][data-event="rollback.done"]').evaluate((el) => el.scrollIntoView({ block: 'start' }));
  await shot('change-thread');
  await thread.getByRole('button', { name: 'Close thread' }).click();

  await page.getByRole('button', { name: 'Channel settings' }).click();
  const settings = page.getByRole('dialog');
  await settings.getByRole('tab', { name: 'Feeds' }).click();
  await expect(settings.getByTestId('feed-row')).toHaveCount(4);
  await shot('feeds-tab');

  await settings.getByRole('button', { name: 'New feed' }).click();
  const form = page.getByRole('dialog', { name: 'New feed' });
  await form.getByLabel('Name').fill('Production deploys');
  await form.getByLabel('Project', { exact: true }).fill('billing-api');
  await shot('new-feed-form');
  await form.getByRole('button', { name: 'Create feed' }).click();
  const ready = page.getByRole('dialog', { name: 'Production deploys is ready' });
  await expect(ready).toBeVisible();
  await shot('new-feed-ready');
  await ready.getByRole('button', { name: 'I have copied it' }).click();
});
