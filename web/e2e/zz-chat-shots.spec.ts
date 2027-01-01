import { mkdirSync } from 'node:fs';
import path from 'node:path';
import type { Page } from '@playwright/test';
import { expect, test } from './support/fixtures';
import { apiAs, idOf } from './support/meetings';
import { layoutProblems } from './support/layout';

// Screenshots of the chat screens for a person to look at. Not part of the
// suite: it runs only with CHAT_SHOTS=1.
test.skip(!process.env.CHAT_SHOTS, 'screenshots only on request');

const OUT = process.env.CHAT_SHOTS_DIR ?? path.resolve('chat-shots');
mkdirSync(OUT, { recursive: true });

const ROOM = 'platform-shots';
let ids: { room: string; empty: string; dm: string } | null = null;

async function seed() {
  if (ids) return ids;
  const owner = await apiAs('owner');
  const alice = await apiAs('alice');
  const pat = await apiAs('pat');
  const rooms = (await owner.get('/channels')).channels as { id: string; name: string }[];
  let room = rooms.find((c) => c.name === ROOM)?.id;
  let empty = rooms.find((c) => c.name === 'quiet-corner')?.id;
  if (!room) {
    room = (await owner.post('/channels', { type: 'group', name: ROOM, description: 'Deploys and on-call' })).id as string;
    for (const who of ['alice', 'pat', 'mia'] as const) await owner.post(`/channels/${room}/members`, { userId: idOf(who) });
    const say = async (api: typeof owner, content: string, replyTo?: string) =>
      (await api.post(`/channels/${room}/messages`, { content, tempId: `s-${Date.now()}-${Math.random()}`, replyTo })).id as string;
    const root = await say(pat, 'Release 2.14 is on staging. Can someone run the call checks before 4?');
    await say(pat, 'The notes are in the usual place.');
    await alice.post(`/messages/${root}/reactions`, { emoji: '👍' });
    await owner.post(`/messages/${root}/reactions`, { emoji: '👍' });
    await owner.post(`/messages/${root}/reactions`, { emoji: '👀' });
    for (const [api, text] of [
      [alice, 'On it.'],
      [owner, 'Thanks. Backgrounds too please.'],
      [alice, 'Backgrounds pass.'],
      [pat, 'Great, shipping after lunch.'],
    ] as const) {
      await say(api, text, root);
    }
    await say(alice, 'Ran them. Screen share and backgrounds pass. One flaky reconnect on a weak network, ticket below.');
    await say(alice, 'Averyveryverylongwordwithoutanyspacesthatmustwrapinsteadofrunningoffthescreenedge_0123456789');
    await say(owner, '@alice thanks. Ship today, fix the reconnect in 2.14.1.');
    empty = (await owner.post('/channels', { type: 'group', name: 'quiet-corner' })).id as string;
  }
  const dm = (await owner.post('/channels/direct', { userId: idOf('alice') })).id as string;
  // Other specs may have written in this conversation already: the shots need their own turns.
  const dmDay = (await owner.get(`/channels/${dm}/messages?unit=day`)) as { messages?: { content?: string }[] };
  if (!dmDay.messages?.some((m) => m.content?.startsWith('Will do'))) {
    await alice.post(`/channels/${dm}/messages`, { content: 'Are you joining the 4 o’clock?', tempId: `d-${Date.now()}` });
    await owner.post(`/channels/${dm}/messages`, { content: 'Yes, a few minutes late.', tempId: `d2-${Date.now()}` });
    await owner.post(`/channels/${dm}/messages`, { content: 'Start without me if I am not there by five past.', tempId: `d3-${Date.now()}` });
    await alice.post(`/channels/${dm}/messages`, { content: 'Will do 👍', tempId: `d4-${Date.now()}` });
  }
  await Promise.all([owner.dispose(), alice.dispose(), pat.dispose()]);
  ids = { room: room!, empty: empty!, dm };
  return ids;
}

async function shot(page: Page, name: string, phone: boolean) {
  await page.waitForTimeout(500);
  const report = await layoutProblems(page, { phone });
  if (report.problems.length) console.log(`LAYOUT ${name}:`, report.problems.join(' | '));
  if (report.notes.length) console.log(`NOTES ${name}:`, report.notes.join(' | '));
  await page.screenshot({ path: path.join(OUT, `${name}.png`) });
}

const WIDTHS = [360, 768, 1280] as const;

for (const width of WIDTHS) {
  for (const theme of ['light', 'dark'] as const) {
    test(`chat ${width} ${theme}`, async ({ as }) => {
      test.setTimeout(300_000);
      const s = await seed();
      const phone = width < 768;
      const sfx = `${width}-${theme}`;
      // A phone is a touch screen: no hover, and the message's actions in sight.
      const { page } = await as('owner', { width, height: phone ? 780 : 860, theme, ...(phone ? { phone: 'android' as const } : {}) });

      await page.goto('/chat');
      await expect(page.getByRole('heading', { name: 'Chat', level: 1 })).toBeVisible();
      await shot(page, `list-${sfx}`, phone);

      await page.goto(`/chat/${s.room}`);
      await expect(page.getByText('Ship today, fix the reconnect', { exact: false })).toBeVisible();
      await shot(page, `channel-${sfx}`, phone);

      const msg = page.locator('[data-message-id]', { hasText: 'Ran them.' }).last();
      if (!phone) {
        await msg.hover();
        await shot(page, `channel-hover-${sfx}`, phone);
        await page.getByPlaceholder(/Message/).click();
        await page.keyboard.press('Shift+Tab');
      }
      await msg.getByRole('button', { name: 'Message actions' }).click();
      await shot(page, `actions-${sfx}`, phone);
      const select = phone ? page.getByRole('dialog').getByRole('button', { name: 'Select messages' }) : page.getByRole('menuitem', { name: 'Select messages' });
      await select.click();
      await expect(page.getByTestId('selection-bar')).toBeVisible();
      await shot(page, `selecting-${sfx}`, phone);
      await page.getByRole('button', { name: 'Stop selecting' }).click();

      await page.locator('[data-message-id]').getByRole('button', { name: /4 replies/ }).first().click();
      await expect(page.getByRole('heading', { name: 'Thread' })).toBeVisible();
      await shot(page, `thread-${sfx}`, phone);
      await page.getByRole('button', { name: 'Close thread' }).click();

      await page.getByRole('textbox', { name: 'Message' }).fill('Drafting a reply with @');
      await shot(page, `composer-typed-${sfx}`, phone);
      await page.getByRole('textbox', { name: 'Message' }).fill('');

      await page.goto(`/chat/${s.dm}`);
      await expect(page.getByText('Will do', { exact: false })).toBeVisible();
      await shot(page, `dm-${sfx}`, phone);
      if (!phone) {
        await page.locator('[data-message-id]', { hasText: 'Start without me' }).hover();
        await shot(page, `dm-hover-${sfx}`, phone);
      } else {
        await page.locator('[data-message-id]', { hasText: 'Start without me' }).getByRole('button', { name: 'Message actions' }).click();
        await shot(page, `dm-actions-${sfx}`, phone);
        await page.keyboard.press('Escape');
      }

      await page.goto(`/chat/${s.empty}`);
      await expect(page.getByText('No messages yet')).toBeVisible();
      await shot(page, `empty-${sfx}`, phone);
    });
  }
}
