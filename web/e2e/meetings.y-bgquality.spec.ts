import { readFileSync } from 'node:fs';
import { availableParallelism } from 'node:os';
import type { Browser, Page } from '@playwright/test';
import { expect, openSession, test, type Session } from './support/fixtures';
import type { Api } from './support/api';
import { apiAs, createCall, idOf, joinCall, lobbyJoin, prejoinScreen } from './support/meetings';
import { PEOPLE } from './support/people';
import { COLOURS, addOrgPictures, removeOrgPictures, type OrgPicture } from './support/orgPictures';

// Found while building PR #162: with a background on, the others saw you less
// sharply than without one. Measured on this computer, which has no graphics
// card: the camera was still sent at 1280 by 720, but at 4 to 5 frames a
// second instead of 20, because MediaPipe ran as WebGL shaders drawn in
// software. LiveKit takes a copy of the camera that sends fewer than 10
// packets a second for stopped, so the 640 and 1280 copies were passed over
// and the others were sent the 320-wide one, however large they had you.
//
// Checked from the sender's own peer connection, as which copy LiveKit then
// forwards depends on the receiver's connection (#163): each copy of the
// camera that is on is sent at its full size and often enough (LEAST_FPS).

const TEMPLATE = new URL('../../docs/branding/cognecto-call-background-dark.png', import.meta.url);

/**
 * The least frame rate each copy of the camera must be sent at. LiveKit wants
 * 5 packets of a copy every half second to forward it, which a still picture
 * at 10 frames a second only just gives. Measured on a laptop without a
 * graphics card, busy with other test runs: 2.8 to 5.6 before the fix, 7 to
 * 12.6 after it, and down to 4.5 with the machine loaded twice over, so the bar
 * is set between the two and the best reading over half a minute is taken.
 *
 * A machine with two processors, as GitHub gives a private repository, cannot
 * tell the two apart: it is wholly busy before any background is on, and the
 * fixed app gave 6 to 7.3 there one day and 3.2 to 3.9 another. There the sizes
 * are still checked, and that frames keep coming; the pace is checked wherever
 * the suite runs with more, as it does before every pull request.
 */
const LEAST_FPS = availableParallelism() >= 4 ? 6 : 1;

/** Keeps the page's peer connections where a test can read what it sends and receives. */
async function watchPeerConnections(session: Session) {
  await session.context.addInitScript(() => {
    const Original = window.RTCPeerConnection;
    const seen: RTCPeerConnection[] = [];
    (window as unknown as { __peerConnections: RTCPeerConnection[] }).__peerConnections = seen;
    const Watched = function (this: unknown, ...args: ConstructorParameters<typeof RTCPeerConnection>) {
      const pc = new Original(...args);
      seen.push(pc);
      return pc;
    } as unknown as typeof RTCPeerConnection;
    Watched.prototype = Original.prototype;
    Object.setPrototypeOf(Watched, Original);
    window.RTCPeerConnection = Watched;
  });
}

interface Layer {
  rid: string;
  active: boolean;
  scale: number;
  width: number;
  height: number;
  fps: number;
  kbps: number;
  limited: string;
}
interface Sent {
  /** The size of the track the camera is sent from: the processor's output, with a background on. */
  track: { width: number; height: number };
  layers: Layer[];
}

/** What the page sends of its camera over `ms`: each simulcast layer, as encoded. */
async function sentCamera(page: Page, ms = 3_000): Promise<Sent | null> {
  return page.evaluate(async (ms) => {
    const pcs = (window as unknown as { __peerConnections?: RTCPeerConnection[] }).__peerConnections ?? [];
    const sender = pcs
      .filter((pc) => pc.connectionState !== 'closed')
      .flatMap((pc) => pc.getSenders())
      .find((s) => s.track?.kind === 'video');
    if (!sender?.track) return null;
    const read = async () => {
      const out = new Map<string, Record<string, unknown>>();
      (await sender.getStats()).forEach((s) => {
        if (s.type === 'outbound-rtp' && s.kind === 'video') out.set(String(s.rid ?? ''), s as Record<string, unknown>);
      });
      return out;
    };
    const a = await read();
    const t0 = performance.now();
    await new Promise((r) => setTimeout(r, ms));
    const b = await read();
    const secs = (performance.now() - t0) / 1000;
    const params = sender.getParameters().encodings;
    const settings = sender.track.getSettings();
    const layers = [...b.entries()].map(([rid, s]) => {
      const before = a.get(rid) ?? {};
      const enc = params.find((e) => (e.rid ?? '') === rid) ?? params[0];
      return {
        rid,
        active: enc?.active !== false,
        scale: enc?.scaleResolutionDownBy ?? 1,
        width: Number(s.frameWidth ?? 0),
        height: Number(s.frameHeight ?? 0),
        fps: Math.round(((Number(s.framesEncoded ?? 0) - Number(before.framesEncoded ?? 0)) / secs) * 10) / 10,
        kbps: Math.round(((Number(s.bytesSent ?? 0) - Number(before.bytesSent ?? 0)) * 8) / secs / 1000),
        limited: String(s.qualityLimitationReason ?? ''),
      };
    });
    layers.sort((x, y) => x.scale - y.scale);
    return { track: { width: settings.width ?? 0, height: settings.height ?? 0 }, layers };
  }, ms);
}

const describeSent = (s: Sent | null) =>
  !s
    ? 'nothing sent'
    : `track ${s.track.width}x${s.track.height}; ` +
      s.layers.map((l) => `${l.rid || '-'}${l.active ? '' : '(off)'} ${l.width}x${l.height} ${l.fps}fps ${l.kbps}kbps ${l.limited}`).join(' | ');

/** The share of this computer's processors kept busy over a stretch, from /proc/stat; null where there is none. */
function cpuSample(): number[] | null {
  try {
    return readFileSync('/proc/stat', 'utf8').split('\n')[0].trim().split(/\s+/).slice(1).map(Number);
  } catch {
    return null;
  }
}
const busyShare = (a: number[] | null, b: number[] | null) => {
  if (!a || !b) return 'unknown';
  const d = b.map((v, i) => v - a[i]);
  const total = d.reduce((x, y) => x + y, 0);
  const idle = d[3] + (d[4] ?? 0);
  return `${Math.round((100 * (total - idle)) / Math.max(1, total))}%`;
};

/** Pins a person's tile to the stage, from the button that shows on hover. */
async function pinTile(page: Page, name: string) {
  await page.getByText(name, { exact: false }).first().hover();
  await page.getByRole('button', { name: `Pin ${name}` }).click();
}

/** The size the other person's video arrives at. */
const received = (page: Page) =>
  page.evaluate(() => {
    const v = document.querySelector<HTMLVideoElement>('video:not([data-lk-local-participant="true"])');
    return v ? `${v.videoWidth}x${v.videoHeight}` : 'none';
  });

/**
 * The camera as sent once it has settled: the browser starts every copy small
 * and slow and raises it as its estimate of the connection grows. Read until
 * every copy that is on meets the bar, or `ms` is up, and logged: the last
 * reading, which is the first to meet it if one did.
 */
async function settled(page: Page, label: string, ms = 30_000): Promise<Sent | null> {
  const end = Date.now() + ms;
  const cpu = cpuSample();
  let got: Sent | null = null;
  while (Date.now() < end) {
    got = await sentCamera(page);
    if (sharp(got)) break;
  }
  console.log(`${label}: ${describeSent(got)}; machine ${busyShare(cpu, cpuSample())} busy`);
  return got;
}

/** Whether every copy of the camera that is on is sent at its full size, and often enough. */
const sharp = (s: Sent | null) =>
  !!s &&
  s.track.width === 1280 &&
  s.track.height === 720 &&
  s.layers.some((l) => l.active) &&
  s.layers.filter((l) => l.active).every((l) => l.width === Math.round(1280 / l.scale) && l.fps >= LEAST_FPS);

test.describe('a background keeps the camera sharp', () => {
  let apart: Browser | undefined;
  let admin: Api;
  let pictures: OrgPicture[] = [];
  test.beforeAll(async () => {
    admin = await apiAs('owner');
    pictures = await addOrgPictures(admin, { Night: COLOURS.night });
    const res = await admin.ctx.put('/api/org/call-backgrounds/dark', {
      data: readFileSync(TEMPLATE.pathname),
      headers: { 'Content-Type': 'image/png' },
    });
    if (!res.ok()) throw new Error(`company background: ${res.status()} ${await res.text()}`);
  });
  test.afterAll(async () => {
    await removeOrgPictures(admin, pictures);
    await admin.del('/org/call-backgrounds/dark').catch(() => undefined);
    await admin.dispose();
  });
  test.afterEach(async () => {
    await apart?.close();
    apart = undefined;
  });

  test('blur, a picture and a company background put on in a call are each sent at full size and pace', async ({
    as,
    playwright,
    launchOptions,
  }) => {
    test.setTimeout(240_000);
    const owner = await apiAs('owner');
    const call = await createCall(owner, `Background quality ${Date.now()}`, [idOf('alice')]);
    await owner.dispose();
    // Olivia sends from a browser of her own, as on her own computer; Alice
    // watches her pinned on a large screen, so every copy of the camera is asked for.
    apart = await playwright.chromium.launch(launchOptions);
    const olivia = await openSession(apart, 'owner');
    await watchPeerConnections(olivia);
    const alice = await as('alice', { width: 1920, height: 1080 });
    await joinCall(alice.page, call.id);
    await joinCall(olivia.page, call.id);
    await olivia.page.getByRole('button', { name: 'Turn your camera on' }).click();
    await expect.poll(() => received(alice.page), { timeout: 30_000 }).not.toBe('none');
    await pinTile(alice.page, PEOPLE.owner.name);

    const none = await settled(olivia.page, 'no background');
    expect(sharp(none), `without a background: ${describeSent(none)}`).toBe(true);

    const button = olivia.page.getByTestId('background-effects');
    const menu = olivia.page.getByRole('menu', { name: 'Background effects' });
    for (const name of ['Blur', 'Night', 'Company (dark)']) {
      if (!(await menu.isVisible())) await button.click();
      await menu.getByRole('menuitemradio', { name, exact: true }).click();
      await expect(menu.getByRole('menuitemradio', { name, exact: true })).toHaveAttribute('aria-checked', 'true');
      await expect(button.locator('.animate-spin')).toHaveCount(0, { timeout: 45_000 });
      await olivia.page.keyboard.press('Escape');
      await expect(menu).toBeHidden();
      const got = await settled(olivia.page, name);
      // Logged only: which copy reaches Alice is LiveKit's choice by her connection.
      console.log(`  Alice receives ${await received(alice.page)}`);
      expect(sharp(got), `${name}: ${describeSent(got)}`).toBe(true);
    }
  });

  test('a background chosen before joining is sent at full size and pace from the start', async ({ as, playwright, launchOptions }) => {
    test.setTimeout(180_000);
    const owner = await apiAs('owner');
    const call = await createCall(owner, `Background quality before joining ${Date.now()}`, [idOf('alice')]);
    await owner.dispose();
    const alice = await as('alice', { width: 1920, height: 1080 });
    await joinCall(alice.page, call.id);

    apart = await playwright.chromium.launch(launchOptions);
    const olivia = await openSession(apart, 'owner');
    await watchPeerConnections(olivia);
    await olivia.page.goto(`/calls/${call.id}`);
    await expect(prejoinScreen(olivia.page)).toBeVisible({ timeout: 30_000 });
    const camera = olivia.page.getByRole('button', { name: 'Turn your camera on' });
    if (await camera.isVisible()) await camera.click();
    const button = olivia.page.getByTestId('background-effects');
    await expect(button).toBeEnabled({ timeout: 20_000 });
    await button.click();
    await olivia.page.getByRole('menuitemradio', { name: 'Blur', exact: true }).click();
    await olivia.page.keyboard.press('Escape');
    await expect(button).toHaveAttribute('aria-pressed', 'true');
    await expect(button.locator('.animate-spin')).toHaveCount(0, { timeout: 30_000 });
    await lobbyJoin(olivia.page).click();
    await expect(olivia.page.getByRole('button', { name: 'Leave the call' }).first()).toBeVisible({ timeout: 30_000 });
    await expect.poll(() => received(alice.page), { timeout: 30_000 }).not.toBe('none');
    await pinTile(alice.page, PEOPLE.owner.name);

    const got = await settled(olivia.page, 'blur chosen before joining');
    console.log(`  Alice receives ${await received(alice.page)}`);
    expect(sharp(got), describeSent(got)).toBe(true);
  });
});
