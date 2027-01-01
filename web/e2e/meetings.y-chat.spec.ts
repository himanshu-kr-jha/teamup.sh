import { expect, test } from './support/fixtures';
import { apiAs, idOf, sql } from './support/meetings';
import { readState } from './support/people';

// Mentions, history a day at a time, closing with Esc, several files at once,
// and voice and video messages recorded on the spot. Against the real stack;
// the browser's microphone and camera are Chromium's fake devices.

const composer = (page: import('@playwright/test').Page) => page.getByRole('textbox', { name: 'Message', exact: true });

test.describe('mentions', () => {
  test('typing @ suggests people, the mention shows as @Name, and the person is notified', async ({ as }) => {
    const olivia = await as('owner');
    const { channelId } = readState();
    const alice = await apiAs('alice');
    const before = ((await alice.get('/notifications')).notifications as Array<{ type: string }> | undefined)?.length ?? 0;

    await olivia.page.goto(`/chat/${channelId}`);
    await composer(olivia.page).click();
    await composer(olivia.page).pressSequentially('thanks @ali');
    const suggestions = olivia.page.getByRole('listbox', { name: 'People to mention' });
    await expect(suggestions.getByRole('option', { name: /Alice Archer/ })).toBeVisible();
    await composer(olivia.page).press('Enter');
    await expect(composer(olivia.page)).toHaveValue('thanks @alice ');
    const text = `for the notes ${Date.now()}`;
    await composer(olivia.page).pressSequentially(text);
    await composer(olivia.page).press('Enter');

    const bubble = olivia.page.locator('div.group', { hasText: text }).last();
    await expect(bubble.getByTestId('mention')).toHaveText('@Alice Archer');

    await expect
      .poll(async () => {
        const list = (await alice.get('/notifications')).notifications as Array<{ type: string; title: string }>;
        return list.filter((n) => n.type === 'chat.mention').length;
      })
      .toBeGreaterThan(0);
    expect(((await alice.get('/notifications')).notifications as unknown[]).length).toBeGreaterThan(before);

    // Esc closes the suggestions first, and only then the conversation.
    await composer(olivia.page).pressSequentially('@');
    await expect(suggestions).toBeVisible();
    await olivia.page.keyboard.press('Escape');
    await expect(suggestions).toBeHidden();
    await expect(olivia.page).toHaveURL(new RegExp(`/chat/${channelId}$`));
    await olivia.page.keyboard.press('Escape');
    await expect(olivia.page).toHaveURL(/\/chat$/);
    await expect(olivia.page.getByTestId('no-conversation')).toBeVisible();
    await expect(composer(olivia.page)).toHaveCount(0);
  });
});

test.describe('links', () => {
  test('web addresses in a message are links: outside ones open in a new tab, TeamUp ones in place', async ({ as, baseURL }) => {
    const olivia = await as('owner');
    const alice = await as('alice');
    const { channelId } = readState();
    const tag = Date.now();
    const text = `notes ${tag}: https://example.com/plan?x=1. Also www.example.org, javascript:alert(1), the call ${baseURL}/calendar and https://medium.com/@alice/post`;

    await olivia.page.goto(`/chat/${channelId}`);
    await composer(olivia.page).fill(text);
    await composer(olivia.page).press('Enter');

    // Alice reads it.
    await alice.page.goto(`/chat/${channelId}`);
    const bubble = alice.page.locator('div.group', { hasText: `notes ${tag}` }).last();
    const plan = bubble.getByRole('link', { name: 'https://example.com/plan?x=1' });
    await expect(plan).toHaveAttribute('href', 'https://example.com/plan?x=1');
    await expect(plan).toHaveAttribute('target', '_blank');
    await expect(plan).toHaveAttribute('rel', /noopener/);
    await expect(bubble.getByRole('link', { name: 'www.example.org' })).toHaveAttribute('href', 'https://www.example.org');
    // An @ in an address is part of it, not a mention.
    await expect(bubble.getByRole('link', { name: 'https://medium.com/@alice/post' })).toBeVisible();
    await expect(bubble.getByTestId('mention')).toHaveCount(0);
    // Never a script, whatever is typed.
    await expect(bubble.getByRole('link')).toHaveCount(4);
    await expect(bubble).toContainText('javascript:alert(1)');

    // A link to TeamUp opens right here.
    const tabs = alice.page.context().pages().length;
    await bubble.getByRole('link', { name: `${baseURL}/calendar` }).click();
    await expect(alice.page).toHaveURL(/\/calendar$/);
    expect(alice.page.context().pages().length).toBe(tabs);
  });
});

test.describe('links in tasks', () => {
  test('a task description and its comments link their web addresses', async ({ as }) => {
    const owner = await apiAs('owner');
    const task = await owner.post('/tasks', {
      title: `Linked task ${Date.now()}`,
      assigneeId: idOf('alice'),
      description: 'Spec at https://example.com/spec.',
    });
    const alice = await as('alice');
    await alice.page.goto(`/tasks/${task.id}`);
    const spec = alice.page.getByRole('link', { name: 'https://example.com/spec' });
    await expect(spec).toHaveAttribute('href', 'https://example.com/spec');
    await expect(spec).toHaveAttribute('target', '_blank');

    await alice.page.getByRole('button', { name: 'Add Comment' }).click();
    await alice.page.getByPlaceholder('Write a comment…').fill('Draft is at www.example.org/draft');
    await alice.page.getByRole('button', { name: 'Post comment' }).click();
    await expect(alice.page.getByRole('link', { name: 'www.example.org/draft' })).toHaveAttribute('href', 'https://www.example.org/draft');
  });
});

test.describe('history', () => {
  test('a conversation opens on its newest day and loads the day before on the way up', async ({ as }) => {
    const owner = await apiAs('owner');
    const room = await owner.post('/channels', { type: 'group', name: `days-${Date.now()}` });
    const org = sql(`SELECT org_id FROM channels WHERE id = '${room.id}'`);
    // Sixty messages on each of two days, a week apart: more than a window holds.
    sql(`INSERT INTO messages (org_id, channel_id, user_id, content, created_at)
         SELECT '${org}', '${room.id}', '${idOf('owner')}', 'older day ' || g, NOW() - INTERVAL '8 days' + g * INTERVAL '1 minute'
         FROM generate_series(1, 60) g`);
    sql(`INSERT INTO messages (org_id, channel_id, user_id, content, created_at)
         SELECT '${org}', '${room.id}', '${idOf('owner')}', 'newer day ' || g, date_trunc('day', NOW()) + g * INTERVAL '1 minute'
         FROM generate_series(1, 60) g`);

    const olivia = await as('owner');
    const first = olivia.page.waitForRequest((r) => r.url().includes(`/channels/${room.id}/messages`) && r.url().includes('unit=day'));
    await olivia.page.goto(`/chat/${room.id}`);
    await first;
    await expect(olivia.page.getByText('newer day 60', { exact: true })).toBeVisible();
    await expect(olivia.page.getByText('older day 60', { exact: true })).toHaveCount(0);

    // Scrolling to the top brings the day before, wherever it is.
    const list = olivia.page.locator('div.overflow-y-auto', { has: olivia.page.getByText('newer day 1', { exact: true }) }).last();
    await list.evaluate((el) => el.scrollTo(0, 0));
    await expect(olivia.page.getByText('older day 60', { exact: true })).toBeAttached({ timeout: 15_000 });
    await list.evaluate((el) => el.scrollTo(0, 0));
    await expect(olivia.page.getByText(/This is the beginning of/)).toBeVisible({ timeout: 15_000 });
  });

  // Somebody quick sent before the conversation had loaded: the first read was
  // cancelled, nothing took its place, and the page said "No messages yet",
  // without the history or the message just sent, until a reload.
  test('a message sent before the conversation has loaded shows, with the history', async ({ as }) => {
    const owner = await apiAs('owner');
    const room = await owner.post('/channels', { type: 'group', name: `quick-${Date.now()}` });
    const earlier = `said before ${Date.now()}`;
    await owner.post(`/channels/${room.id}/messages`, { content: earlier, tempId: `t-${Date.now()}` });

    const olivia = await as('owner');
    const page = olivia.page;
    // The first read of the conversation is answered from before the message
    // exists, and only after the send is over: the slowest it can go.
    let sendDone!: () => void;
    const sent = new Promise<void>((resolve) => (sendDone = resolve));
    let held = false;
    await page.route((url) => url.pathname === `/api/channels/${room.id}/messages` && url.searchParams.get('unit') === 'day', async (route) => {
      if (held || route.request().method() !== 'GET') return route.fallback();
      held = true;
      const answer = await route.fetch();
      await sent;
      await route.fulfill({ response: answer }).catch(() => {});
    });
    page.on('requestfinished', (r) => {
      if (r.method() === 'POST' && r.url().endsWith(`/channels/${room.id}/messages`)) sendDone();
    });

    await page.goto(`/chat/${room.id}`);
    await expect(page.getByRole('status', { name: 'Loading messages' })).toBeAttached();
    const text = `quick hello ${Date.now()}`;
    await composer(page).fill(text);
    await composer(page).press('Enter');
    await sent;
    await expect(page.getByText(text, { exact: true })).toBeVisible();
    await expect(page.getByText(earlier, { exact: true })).toBeVisible();
    await expect(page.getByText('No messages yet')).toHaveCount(0);
    await owner.dispose();
  });
});

test.describe('attachments', () => {
  test('several files go up at once and arrive in one message', async ({ as }) => {
    const olivia = await as('owner');
    const { channelId } = readState();
    await olivia.page.goto(`/chat/${channelId}`);
    const stamp = Date.now();
    const files = ['a', 'b', 'c'].map((n) => ({ name: `${n}-${stamp}.txt`, mimeType: 'text/plain', buffer: Buffer.from(`file ${n}`) }));
    await olivia.page.locator('input[type="file"][aria-label="Attach a file"]').setInputFiles(files);
    await expect(olivia.page.getByText('3 attached. Press Send to share.')).toBeVisible({ timeout: 30_000 });
    await olivia.page.getByRole('button', { name: 'Send', exact: true }).click();
    for (const f of files) await expect(olivia.page.getByText(f.name).last()).toBeVisible();
  });

  // Sent while the last of several files was still going up, the message went
  // without it, and the file turned up afterwards in the box on its own.
  test('a message waits for the files still going up', async ({ as }) => {
    const olivia = await as('owner');
    const { channelId } = readState();
    const page = olivia.page;
    const stamp = Date.now();
    const files = ['first', 'last'].map((n) => ({ name: `${n}-${stamp}.txt`, mimeType: 'text/plain', buffer: Buffer.from(`file ${n}`) }));
    let letGo!: () => void;
    const released = new Promise<void>((resolve) => (letGo = resolve));
    await page.route('**/api/files/upload-url', async (route) => {
      if (route.request().postDataJSON()?.filename === files[1].name) await released;
      await route.fallback();
    });
    await page.goto(`/chat/${channelId}`);
    await page.locator('input[type="file"][aria-label="Attach a file"]').setInputFiles(files);
    await expect(page.getByText('Attached. Press Send to share.')).toBeVisible({ timeout: 30_000 });
    const words = `both files ${stamp}`;
    await composer(page).fill(words);
    const send = page.getByRole('button', { name: 'Send', exact: true });
    await expect(send).toBeDisabled();
    await composer(page).press('Enter');
    await expect(composer(page)).toHaveValue(words);
    letGo();
    await expect(page.getByText('2 attached. Press Send to share.')).toBeVisible({ timeout: 30_000 });
    await send.click();
    const message = page.locator('div.group', { hasText: words }).last();
    for (const f of files) await expect(message.getByText(f.name)).toBeVisible();
    await expect(page.getByText(/attached\. Press Send to share\./)).toHaveCount(0);
  });

  // Reported 27 Nov: a zip or a video of more than 16 MB said "Cannot read
  // properties of null (reading 'map')". Those go up in parts, and the server
  // said a new upload's parts so far were null rather than none.
  test('a file large enough to go up in parts arrives whole', async ({ as }) => {
    test.setTimeout(120_000);
    const olivia = await as('owner');
    const { channelId } = readState();
    await olivia.page.goto(`/chat/${channelId}`);
    const size = 40 << 20;
    const name = `archive-${Date.now()}.zip`;
    const completed = olivia.page.waitForResponse(
      (r) => r.request().method() === 'POST' && /\/api\/files\/multipart\/[^/]+\/complete$/.test(r.url()),
      { timeout: 90_000 }
    );
    await olivia.page
      .locator('input[type="file"][aria-label="Attach a file"]')
      .setInputFiles({ name, mimeType: 'application/zip', buffer: Buffer.alloc(size, 7) });
    await expect(olivia.page.getByText('Attached. Press Send to share.')).toBeVisible({ timeout: 90_000 });
    const recorded = await (await completed).json();
    expect(recorded.sizeBytes, 'what storage holds').toBe(size);
    await olivia.page.getByRole('button', { name: 'Send', exact: true }).click();
    await expect(olivia.page.getByText(name).last()).toBeVisible();
  });

  test('a voice message and a video message are recorded on the spot and play where they were sent', async ({ as }) => {
    const olivia = await as('owner');
    await olivia.context.grantPermissions(['microphone', 'camera']);
    const { channelId } = readState();
    await olivia.page.goto(`/chat/${channelId}`);

    await olivia.page.getByRole('button', { name: 'Record a voice message' }).click();
    const bar = olivia.page.getByRole('group', { name: 'Recording a voice message' });
    await expect(bar.getByTestId('recording-time')).toHaveText('0:02', { timeout: 10_000 });
    // It shows it is hearing something.
    await expect(bar.getByTestId('recording-level')).toBeVisible();
    await bar.getByRole('button', { name: 'Done' }).click();
    await expect(olivia.page.getByText('Attached. Press Send to share.')).toBeVisible({ timeout: 30_000 });
    await olivia.page.getByRole('button', { name: 'Send', exact: true }).click();
    const voice = olivia.page.getByTestId('voice-message').last();
    await expect(voice).toBeVisible({ timeout: 15_000 });
    await expect
      .poll(() => voice.locator('audio').evaluate((a: HTMLAudioElement) => a.readyState), { timeout: 15_000 })
      .toBeGreaterThan(0);
    // TeamUp's own player: its length, then playing.
    await expect(voice.getByTestId('voice-time')).toHaveText(/^0:0[1-3]$/, { timeout: 10_000 });
    await voice.getByRole('button', { name: 'Play the voice message' }).click();
    await expect(voice.getByRole('button', { name: 'Pause the voice message' })).toBeVisible();
    await expect(voice.getByRole('slider', { name: 'Position in the voice message' })).not.toHaveAttribute('aria-valuenow', '0', { timeout: 5_000 });
    await voice.getByRole('button', { name: /^Playback speed 1 times/ }).click();
    await expect(voice.getByRole('button', { name: /^Playback speed 1.5 times/ })).toBeVisible();

    await olivia.page.getByRole('button', { name: 'Record a video message' }).click();
    const dialog = olivia.page.getByRole('dialog', { name: 'Video message' });
    await dialog.getByRole('button', { name: 'Record' }).click();
    await olivia.page.waitForTimeout(2000);
    await dialog.getByRole('button', { name: 'Stop' }).click();
    await expect(dialog.getByTestId('video-note-preview')).toBeVisible();
    await dialog.getByRole('button', { name: 'Attach' }).click();
    await expect(olivia.page.getByText('Attached. Press Send to share.')).toBeVisible({ timeout: 30_000 });
    await olivia.page.getByRole('button', { name: 'Send', exact: true }).click();
    const video = olivia.page.getByTestId('video-message').last();
    await expect(video).toBeVisible({ timeout: 15_000 });
    await expect
      .poll(() => video.locator('video').evaluate((v: HTMLVideoElement) => v.readyState), { timeout: 15_000 })
      .toBeGreaterThan(0);
    await video.getByRole('button', { name: 'Play the video message' }).click();
    await expect(video.getByRole('button', { name: 'Pause the video message' })).toBeAttached();
  });
});
