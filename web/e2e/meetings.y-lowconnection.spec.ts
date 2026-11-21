import type { Page } from '@playwright/test';
import { expect, test, type Session } from './support/fixtures';
import { apiAs, createCall, idOf, joinCall } from './support/meetings';

// Low-connection mode (web/src/features/calls/LowConnection.tsx). Somebody whose
// connection turns weak has their camera paused and stops receiving the others'
// cameras, so their voice, and the others' voices, keep coming; they are told
// why, and so is everybody else, on their tile. When the connection is good
// again for long enough, video comes back by itself.
//
// Chromium has no way to make WebRTC itself slow (CDP's network throttling does
// not reach it), so the e2e build lets a test say what this device's connection
// measures (window.__teamupLink.quality, VITE_E2E_HOOKS); the rest is the real
// thing: the readings go through the same judgement and timing, the camera
// really stops, the media server really stops sending the others' video, and the
// reason really reaches the others through the media server. The bytes on the
// wire are read from the browser's own peer connections.

/** Keeps every peer connection the page makes, to read what really goes over them. */
async function watchWire(session: Session) {
  await session.context.addInitScript(() => {
    const w = window as unknown as { __pcs: RTCPeerConnection[] };
    w.__pcs = [];
    const Original = window.RTCPeerConnection;
    const Watched = function (this: unknown, ...args: ConstructorParameters<typeof RTCPeerConnection>) {
      const pc = new Original(...args);
      w.__pcs.push(pc);
      return pc;
    } as unknown as typeof RTCPeerConnection;
    Watched.prototype = Original.prototype;
    Object.assign(Watched, Original);
    window.RTCPeerConnection = Watched;
  });
}

type Wire = { inVideo: number; inAudio: number; outVideo: number; outAudio: number };

/** Bytes so far, each way, of camera video and of sound, over every open connection. */
const wire = (page: Page): Promise<Wire> =>
  page.evaluate(async () => {
    const total = { inVideo: 0, inAudio: 0, outVideo: 0, outAudio: 0 };
    for (const pc of (window as unknown as { __pcs: RTCPeerConnection[] }).__pcs) {
      if (pc.connectionState === 'closed') continue;
      (await pc.getStats()).forEach((s: { type: string; kind?: string; bytesReceived?: number; bytesSent?: number }) => {
        if (s.type === 'inbound-rtp') {
          if (s.kind === 'video') total.inVideo += s.bytesReceived ?? 0;
          if (s.kind === 'audio') total.inAudio += s.bytesReceived ?? 0;
        }
        if (s.type === 'outbound-rtp') {
          if (s.kind === 'video') total.outVideo += s.bytesSent ?? 0;
          if (s.kind === 'audio') total.outAudio += s.bytesSent ?? 0;
        }
      });
    }
    return total;
  });

/** How many bytes each way moved over the next few seconds. */
async function flow(page: Page, ms = 3_000): Promise<Wire> {
  const a = await wire(page);
  await page.waitForTimeout(ms);
  const b = await wire(page);
  return { inVideo: b.inVideo - a.inVideo, inAudio: b.inAudio - a.inAudio, outVideo: b.outVideo - a.outVideo, outAudio: b.outAudio - a.outAudio };
}

/** Says what this device's connection measures from now on: 'poor', 'good', or null for the real readings. */
const measure = (page: Page, quality: 'poor' | 'good' | null) =>
  page.evaluate((q) => {
    const w = window as unknown as { __teamupLink?: { quality: string | null } };
    if (!w.__teamupLink) throw new Error('no __teamupLink: is this the e2e build (VITE_E2E_HOOKS)?');
    w.__teamupLink.quality = q;
  }, quality);

/** Every page in the test, to print what each one read of its connection if the test fails. */
const watched: { who: string; page: Page }[] = [];
const watch = (session: Session) => {
  watched.push({ who: session.who, page: session.page });
  return session;
};

const banner = (page: Page) => page.getByTestId('low-connection-banner');
const tileOf = (page: Page, person: string) => page.locator(`[data-testid="participant-tile"][data-person="${person}"]`).first();

/** Olivia and Alice in a call, microphones and cameras on, each receiving the other. */
async function inACall(as: (who: 'owner' | 'alice') => Promise<Session>) {
  const owner = await apiAs('owner');
  const call = await createCall(owner, `Weak line ${Date.now()}`, [idOf('alice')]);
  const olivia = watch(await as('owner'));
  const alice = watch(await as('alice'));
  await watchWire(olivia);
  await watchWire(alice);
  await joinCall(olivia.page, call.id);
  await joinCall(alice.page, call.id);
  for (const page of [olivia.page, alice.page]) {
    await page.getByRole('button', { name: 'Turn your microphone on' }).first().click();
    await page.getByRole('button', { name: 'Turn your camera on' }).first().click();
  }
  // Each has the other's picture before anything changes.
  for (const page of [olivia.page, alice.page]) {
    await expect.poll(async () => (await flow(page, 1_500)).inVideo, { timeout: 30_000 }).toBeGreaterThan(20_000);
  }
  return { call, olivia, alice };
}

test.describe('low-connection mode', () => {
  // eslint-disable-next-line no-empty-pattern -- Playwright needs the fixtures pattern to reach the test info.
  test.afterEach(async ({}, testInfo) => {
    if (testInfo.status !== testInfo.expectedStatus) {
      for (const { who, page } of watched) {
        const readings = await page
          .evaluate(() => (window as unknown as { __teamupLink?: { readings?: string[] } }).__teamupLink?.readings ?? [])
          .catch(() => ['(page gone)']);
        console.log(`${who}'s last readings of the connection:\n  ${readings.join('\n  ')}`);
      }
    }
    watched.length = 0;
  });

  test('a good connection, read for real, never pauses anything', async ({ as }) => {
    test.setTimeout(120_000);
    // No test hook here: LiveKit's quality and the browser's own figures, as in use.
    const { olivia, alice } = await inACall(as);
    await olivia.page.waitForTimeout(20_000);
    for (const page of [olivia.page, alice.page]) {
      await expect(banner(page)).toBeHidden();
      await expect(page.getByTestId('tile-pause-note')).toHaveCount(0);
      expect((await flow(page)).inVideo).toBeGreaterThan(20_000);
    }
  });

  test('a weak connection pauses video both ways, keeps the voices, says why, and comes back by itself', async ({ as }) => {
    test.setTimeout(180_000);
    const { olivia, alice } = await inACall(as);

    await measure(olivia.page, 'poor');
    await expect(banner(olivia.page)).toBeVisible({ timeout: 20_000 });
    await expect(banner(olivia.page)).toContainText(
      'Your connection is weak, so your camera is off and other people’s videos are paused to keep voice clear.'
    );
    await expect(olivia.page.getByRole('button', { name: 'Turn your camera on' }).first()).toBeVisible();

    // Alice sees why Olivia's camera went off; Olivia sees why Alice's picture is gone.
    await expect(tileOf(alice.page, idOf('owner')).getByTestId('tile-pause-note')).toHaveText('Camera paused: weak connection');
    await expect(tileOf(alice.page, idOf('owner'))).toHaveAttribute('data-video-paused', 'weak');
    await expect(tileOf(olivia.page, idOf('alice')).getByTestId('tile-pause-note')).toHaveText('Video paused to save your connection');
    await expect(tileOf(olivia.page, idOf('alice')).locator('video')).toHaveCount(0);

    // On the wire: no camera either way for Olivia, and sound both ways.
    await expect.poll(async () => {
      const f = await flow(olivia.page);
      return f.inVideo < 2_000 && f.outVideo < 2_000;
    }, { timeout: 15_000, message: 'Olivia neither sends nor receives camera video' }).toBe(true);
    const there = await flow(olivia.page);
    expect(there.inAudio, 'Olivia still hears Alice').toBeGreaterThan(3_000);
    expect(there.outAudio, 'Olivia is still heard').toBeGreaterThan(3_000);
    expect((await flow(alice.page)).inAudio, 'Alice still hears Olivia').toBeGreaterThan(3_000);

    // Good again, for long enough: video back both ways, and her camera, which was on.
    await measure(olivia.page, 'good');
    await expect(olivia.page.getByText('Your connection is better, so video is back on.', { exact: true })).toBeVisible({ timeout: 40_000 });
    await expect(banner(olivia.page)).toBeHidden();
    await expect(olivia.page.getByRole('button', { name: 'Turn your camera off' }).first()).toBeVisible();
    await expect(tileOf(alice.page, idOf('owner'))).not.toHaveAttribute('data-video-paused', /.+/);
    await expect.poll(async () => (await flow(olivia.page)).inVideo, { timeout: 20_000 }).toBeGreaterThan(20_000);
    await expect.poll(async () => (await flow(alice.page)).inVideo, { timeout: 20_000 }).toBeGreaterThan(20_000);
  });

  test('a short blip changes nothing, and a camera that was off stays off when video comes back', async ({ as }) => {
    test.setTimeout(180_000);
    const { olivia, alice } = await inACall(as);

    // About two readings of it, well inside the six seconds it takes to act.
    await measure(olivia.page, 'poor');
    await olivia.page.waitForTimeout(2_500);
    await measure(olivia.page, 'good');
    await olivia.page.waitForTimeout(10_000);
    await expect(banner(olivia.page)).toBeHidden();
    await expect(olivia.page.getByRole('button', { name: 'Turn your camera off' }).first()).toBeVisible();
    expect((await flow(olivia.page)).inVideo).toBeGreaterThan(20_000);

    // Camera off by her own hand, then weak: only receiving is paused, and the words say so.
    await olivia.page.getByRole('button', { name: 'Turn your camera off' }).first().click();
    await measure(olivia.page, 'poor');
    await expect(banner(olivia.page)).toContainText('Your connection is weak, so other people’s videos are paused to keep voice clear.', {
      timeout: 20_000,
    });
    await measure(olivia.page, 'good');
    await expect(banner(olivia.page)).toBeHidden({ timeout: 40_000 });
    await expect.poll(async () => (await flow(olivia.page)).inVideo, { timeout: 20_000 }).toBeGreaterThan(20_000);
    // Her camera stays as she left it.
    await expect(olivia.page.getByRole('button', { name: 'Turn your camera on' }).first()).toBeVisible();
    await expect(tileOf(alice.page, idOf('owner'))).not.toHaveAttribute('data-video-paused', /.+/);
  });

  test('turning video back on anyway holds for the call, and it can be paused again', async ({ as }) => {
    test.setTimeout(180_000);
    const { olivia, alice } = await inACall(as);
    await measure(olivia.page, 'poor');
    await expect(banner(olivia.page)).toBeVisible({ timeout: 20_000 });

    await banner(olivia.page).getByRole('button', { name: 'Turn video back on anyway' }).click();
    await expect(banner(olivia.page)).toBeHidden();
    const note = olivia.page.getByTestId('low-connection-note');
    await expect(note).toContainText('Your connection is still weak.');
    await expect(olivia.page.getByRole('button', { name: 'Turn your camera off' }).first()).toBeVisible();
    await expect.poll(async () => (await flow(olivia.page)).inVideo, { timeout: 20_000 }).toBeGreaterThan(20_000);
    await expect(tileOf(alice.page, idOf('owner'))).not.toHaveAttribute('data-video-paused', /.+/);

    // Still weak a while later, and video stays on.
    await olivia.page.waitForTimeout(12_000);
    await expect(banner(olivia.page)).toBeHidden();
    expect((await flow(olivia.page)).outVideo).toBeGreaterThan(20_000);

    await note.getByRole('button', { name: 'Pause video again' }).click();
    await expect(banner(olivia.page)).toBeVisible();
    await expect(tileOf(alice.page, idOf('owner'))).toHaveAttribute('data-video-paused', 'weak');
  });

  test('audio only, chosen from the menu, holds through a reload and is turned off from the banner', async ({ as }) => {
    test.setTimeout(180_000);
    const { olivia, alice } = await inACall(as);

    await olivia.page.getByRole('button', { name: 'More call options' }).click();
    await olivia.page.getByRole('menuitemcheckbox', { name: /Audio only/ }).click();
    await expect(banner(olivia.page)).toContainText('Audio only is on.');
    await expect(tileOf(alice.page, idOf('owner')).getByTestId('tile-pause-note')).toHaveText('Audio only, to save data');
    await expect(tileOf(olivia.page, idOf('alice')).getByTestId('tile-pause-note')).toHaveText('Video off: audio only');
    await expect.poll(async () => {
      const f = await flow(olivia.page);
      return f.inVideo < 2_000 && f.outVideo < 2_000 && f.inAudio > 3_000;
    }, { timeout: 15_000 }).toBe(true);

    await olivia.page.reload();
    await expect(olivia.page.getByRole('button', { name: 'Leave the call' }).first()).toBeVisible({ timeout: 30_000 });
    await expect(banner(olivia.page)).toContainText('Audio only is on.', { timeout: 20_000 });
    await expect(tileOf(alice.page, idOf('owner'))).toHaveAttribute('data-video-paused', 'audioOnly', { timeout: 20_000 });
    await olivia.page.getByRole('button', { name: 'More call options' }).click();
    await expect(olivia.page.getByRole('menuitemcheckbox', { name: /Audio only/ })).toHaveAttribute('aria-checked', 'true');
    await olivia.page.keyboard.press('Escape');

    await banner(olivia.page).getByRole('button', { name: 'Turn audio only off' }).click();
    await expect(banner(olivia.page)).toBeHidden();
    // The camera, on before audio only, comes back with it.
    await expect(olivia.page.getByRole('button', { name: 'Turn your camera off' }).first()).toBeVisible({ timeout: 15_000 });
    await expect(tileOf(alice.page, idOf('owner'))).not.toHaveAttribute('data-video-paused', /.+/);
    await expect.poll(async () => (await flow(olivia.page)).inVideo, { timeout: 20_000 }).toBeGreaterThan(20_000);
  });

  test('joining on a weak connection pauses video, and somebody who comes in later and the corner window still see why', async ({ as }) => {
    test.setTimeout(180_000);
    const owner = await apiAs('owner');
    const call = await createCall(owner, `Weak from the start ${Date.now()}`, [idOf('alice'), idOf('ann')]);
    const alice = watch(await as('alice'));
    await joinCall(alice.page, call.id);
    await alice.page.getByRole('button', { name: 'Turn your camera on' }).first().click();

    const olivia = watch(await as('owner'));
    await olivia.context.addInitScript(() => {
      (window as unknown as { __teamupLink: { quality: string } }).__teamupLink = { quality: 'poor' };
    });
    await joinCall(olivia.page, call.id);
    await olivia.page.getByRole('button', { name: 'Turn your camera on' }).first().click();
    await expect(banner(olivia.page)).toBeVisible({ timeout: 20_000 });
    await expect(tileOf(alice.page, idOf('owner'))).toHaveAttribute('data-video-paused', 'weak');

    // Ann joins after: the reason is already on Olivia.
    const ann = watch(await as('ann'));
    await joinCall(ann.page, call.id);
    await expect(tileOf(ann.page, idOf('owner')).getByTestId('tile-pause-note')).toHaveText('Camera paused: weak connection');

    // Olivia minimises the call: the corner window marks it.
    await olivia.page.getByRole('button', { name: 'Minimise the call' }).click();
    await expect(olivia.page.getByTestId('call-window').getByTestId('low-connection-mark')).toHaveAttribute(
      'aria-label',
      'Video paused: your connection is weak'
    );
    await expect(olivia.page.getByTestId('call-window').getByTestId('tile-pause-note').first()).toBeVisible();
  });
});
