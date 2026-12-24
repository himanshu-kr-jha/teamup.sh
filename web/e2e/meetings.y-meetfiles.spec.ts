import { mkdirSync } from 'node:fs';
import { request, type Page } from '@playwright/test';
import { BASE_URL } from './support/api';
import { filled } from './support/content';
import { expect, test } from './support/fixtures';
import { apiAs, idOf, iso, passPrejoin } from './support/meetings';

// Pictures and files in a meeting's chat: the paperclip, a paste or a drop adds
// them; everybody in the call, a guest included, sees a picture in place and
// opens it larger, reads a PDF and downloads anything else; a guest shares one
// too. After the call, the people invited to it still open its files from the
// call log, and the guest cannot.

const minutesFromNow = (m: number) => new Date(Date.now() + m * 60_000);
const inACall = (page: Page) => page.getByRole('button', { name: 'Leave the call' });
const chatButton = (page: Page) => page.getByTestId('meeting-chat-button');
const chat = (page: Page) => page.getByTestId('meeting-chat');
const fileInput = (page: Page) => chat(page).getByTestId('meeting-chat-file-input');
const sendButton = (page: Page) => chat(page).getByRole('button', { name: 'Send', exact: true });

/** Where screenshots go when MEETFILES_SHOTS names a folder; otherwise none are kept. */
const SHOTS = process.env.MEETFILES_SHOTS;
async function shot(page: Page, name: string) {
  if (!SHOTS) return;
  mkdirSync(SHOTS, { recursive: true });
  await page.waitForTimeout(400);
  await page.screenshot({ path: `${SHOTS}/${name}.png` });
}

/** A real one-page PDF, with the cross-reference offsets a reader checks. */
function onePagePdf(text: string): Buffer {
  const body = `BT /F1 20 Tf 30 90 Td (${text}) Tj ET`;
  const objects = [
    '<< /Type /Catalog /Pages 2 0 R >>',
    '<< /Type /Pages /Kids [3 0 R] /Count 1 >>',
    '<< /Type /Page /Parent 2 0 R /MediaBox [0 0 320 180] /Contents 4 0 R /Resources << /Font << /F1 5 0 R >> >> >>',
    `<< /Length ${body.length} >>\nstream\n${body}\nendstream`,
    '<< /Type /Font /Subtype /Type1 /BaseFont /Helvetica >>',
  ];
  let out = '%PDF-1.4\n';
  const offsets: number[] = [];
  objects.forEach((o, i) => {
    offsets.push(out.length);
    out += `${i + 1} 0 obj\n${o}\nendobj\n`;
  });
  const xref = out.length;
  out += `xref\n0 ${objects.length + 1}\n0000000000 65535 f \n`;
  for (const o of offsets) out += `${String(o).padStart(10, '0')} 00000 n \n`;
  out += `trailer\n<< /Size ${objects.length + 1} /Root 1 0 R >>\nstartxref\n${xref}\n%%EOF\n`;
  return Buffer.from(out, 'latin1');
}

/** A picture of a whiteboard, drawn by the browser, as PNG bytes. */
async function whiteboard(page: Page): Promise<Buffer> {
  const data = await page.evaluate(() => {
    const c = document.createElement('canvas');
    c.width = 480;
    c.height = 300;
    const g = c.getContext('2d')!;
    g.fillStyle = '#f8fafc';
    g.fillRect(0, 0, 480, 300);
    const bars = [120, 180, 90, 220, 160];
    const colours = ['#2563eb', '#16a34a', '#f59e0b', '#db2777', '#7c3aed'];
    bars.forEach((h, i) => {
      g.fillStyle = colours[i];
      g.fillRect(40 + i * 85, 260 - h, 55, h);
    });
    g.fillStyle = '#0f172a';
    g.font = 'bold 22px sans-serif';
    g.fillText('Sprint velocity', 40, 36);
    return c.toDataURL('image/png').split(',')[1];
  });
  return Buffer.from(data, 'base64');
}

/** Whether a picture in the page has really loaded. */
const loaded = (page: Page, alt: string) =>
  page.getByRole('img', { name: alt }).first().evaluate((img: HTMLImageElement) => img.complete && img.naturalWidth > 0);

/** Everybody leaves, and the call is over on the server, so nobody is left busy for the next test. */
async function endCall(owner: Awaited<ReturnType<typeof apiAs>>, id: string, pages: Page[]) {
  for (const page of pages) await inACall(page).click();
  await expect
    .poll(async () => (await owner.get(`/calls/${id}`)).status, { message: 'the call to be over', timeout: 60_000 })
    .toBe('ended');
}

/** Where the message box's bottom edge is, to the pixel. */
const bottomOf = async (page: Page) => {
  const b = (await chat(page).getByLabel('Message to everyone in the call').boundingBox())!;
  return Math.round(b.y + b.height);
};

async function joinAsMember(page: Page, id: string, first: boolean) {
  await page.goto(`/calls/${id}`);
  if (first) await page.getByRole('button', { name: /^Join( now)?$/ }).click();
  else await passPrejoin(page);
  await expect(inACall(page)).toBeVisible({ timeout: 30_000 });
}

test.describe('files in a meeting chat', () => {
  test('a member shares a picture and a PDF, a member and a guest open them, the guest shares one, and afterwards only the invited open them', async ({ as }) => {
    test.setTimeout(240_000);
    const owner = await apiAs('owner');
    const alice = await apiAs('alice');
    const title = `Files review ${Date.now()}`;
    const created = await owner.post('/meetings', {
      title,
      startsAt: iso(minutesFromNow(10)),
      endsAt: iso(minutesFromNow(40)),
      inviteeIds: [idOf('alice')],
    });
    const id = created.meeting.id as string;
    const link = await owner.put(`/calls/${id}/guest-link`, { enabled: true });

    const olivia = await as('owner');
    await joinAsMember(olivia.page, id, true);
    const ally = await as('alice');
    await joinAsMember(ally.page, id, false);

    // Olivia attaches a picture and a PDF with the paperclip; each shows before it is sent.
    await chatButton(olivia.page).click();
    await expect(chat(olivia.page).getByRole('button', { name: 'Attach a picture or file' })).toBeVisible();
    const picture = await whiteboard(olivia.page);
    await fileInput(olivia.page).setInputFiles([
      { name: 'whiteboard.png', mimeType: 'image/png', buffer: picture },
      { name: 'Quarterly plan.pdf', mimeType: 'application/pdf', buffer: onePagePdf('Quarterly plan') },
    ]);
    const staged = chat(olivia.page).getByRole('list', { name: 'Files to send' });
    await expect(staged.getByRole('listitem')).toHaveCount(2, { timeout: 20_000 });
    await expect(chat(olivia.page)).toContainText('2 attached');
    await expect(sendButton(olivia.page)).toBeEnabled();
    await shot(olivia.page, 'desktop-light-staged');
    await chat(olivia.page).getByLabel('Message to everyone in the call').fill('The plan and the board');
    await sendButton(olivia.page).click();
    await expect(staged).toHaveCount(0);

    const sent = chat(olivia.page).getByTestId('meeting-chat-message').last();
    await expect(sent).toContainText('The plan and the board');
    await expect(sent.getByRole('button', { name: 'Open whiteboard.png' })).toBeVisible({ timeout: 15_000 });
    await expect(sent.getByRole('button', { name: 'Open Quarterly plan.pdf' })).toBeVisible();
    await expect.poll(() => loaded(olivia.page, 'whiteboard.png'), { timeout: 15_000 }).toBe(true);
    await shot(olivia.page, 'desktop-light-sent');

    // Alice, with the chat closed, is told what came; she opens the picture larger, then reads the PDF.
    await expect(ally.page.getByTestId('meeting-chat-preview')).toContainText('The plan and the board', { timeout: 15_000 });
    await chatButton(ally.page).click();
    const got = chat(ally.page).getByTestId('meeting-chat-message').last();
    await expect.poll(() => loaded(ally.page, 'whiteboard.png'), { timeout: 15_000 }).toBe(true);
    await got.getByRole('button', { name: 'Open whiteboard.png' }).click();
    const lightbox = ally.page.getByRole('dialog', { name: 'whiteboard.png' });
    await expect(lightbox).toBeVisible();
    await expect.poll(() => lightbox.getByRole('img', { name: 'whiteboard.png' }).evaluate((img: HTMLImageElement) => img.naturalWidth)).toBe(480);
    await lightbox.getByRole('button', { name: 'Close' }).click();
    await got.getByRole('button', { name: 'Open Quarterly plan.pdf' }).click();
    const viewer = ally.page.getByRole('dialog', { name: 'Quarterly plan.pdf' });
    await expect(viewer.getByTestId('pdf-page').first()).toHaveAttribute('data-drawn', 'true', { timeout: 30_000 });
    await expect(viewer).toContainText('1 page');
    await viewer.getByRole('button', { name: 'Close' }).click();

    // A guest comes in, sees both and opens both, through their own key.
    const guest = await as('sam', { signedOut: true });
    await guest.page.goto(link.directPath as string);
    await guest.page.getByLabel('Your name').fill('Pat Partner');
    await guest.page.getByRole('button', { name: 'Join the meeting' }).click();
    await expect(guest.page.getByRole('button', { name: 'Leave' })).toBeVisible({ timeout: 30_000 });
    // The guest's page asks for the picture with their key, which is all a guest has.
    const guestKeyAsked = guest.page.waitForRequest((r) => r.url().includes('/chat/files/') && !!r.headers()['x-guest-key']);
    await chatButton(guest.page).click();
    await expect.poll(() => loaded(guest.page, 'whiteboard.png'), { timeout: 15_000 }).toBe(true);
    const asked = await guestKeyAsked;
    const guestKey = asked.headers()['x-guest-key'];
    const guestFilePath = new URL(asked.url()).pathname;
    await chat(guest.page).getByRole('button', { name: 'Open Quarterly plan.pdf' }).click();
    const guestViewer = guest.page.getByRole('dialog', { name: 'Quarterly plan.pdf' });
    await expect(guestViewer.getByTestId('pdf-page').first()).toHaveAttribute('data-drawn', 'true', { timeout: 30_000 });
    await guestViewer.getByRole('button', { name: 'Close' }).click();

    // A file too large is refused at once, in plain words, and nothing goes up.
    await fileInput(guest.page).setInputFiles({ name: 'screen recording.mp4', mimeType: 'video/mp4', buffer: filled('screen recording.mp4', 17 * 1024 * 1024, 0) });
    await expect(chat(guest.page).getByTestId('meeting-chat-file-problem')).toHaveText(
      'screen recording.mp4 is 17 MB. Files in a meeting can be up to 16 MB.'
    );
    await expect(chat(guest.page).getByTestId('meeting-chat-uploading')).toHaveCount(0);
    await shot(guest.page, 'desktop-light-guest-refused');
    await chat(guest.page).getByTestId('meeting-chat-file-problem').getByRole('button', { name: 'Dismiss' }).click();

    // The guest shares a file of their own, which Olivia downloads under its name.
    await fileInput(guest.page).setInputFiles({ name: 'Partner notes.txt', mimeType: 'text/plain', buffer: Buffer.from('Ship on Friday.\n') });
    await expect(chat(guest.page).getByRole('list', { name: 'Files to send' }).getByRole('listitem')).toHaveCount(1, { timeout: 20_000 });
    await sendButton(guest.page).click();
    await expect(chat(guest.page).getByTestId('meeting-chat-message').last().getByText('Partner notes.txt')).toBeVisible({ timeout: 15_000 });
    const fromGuest = chat(olivia.page).getByTestId('meeting-chat-message').last();
    await expect(fromGuest).toContainText('Pat Partner (guest)', { timeout: 15_000 });
    const download = olivia.page.waitForEvent('download');
    await fromGuest.getByRole('button', { name: /^Partner notes\.txt/ }).click();
    expect((await download).suggestedFilename()).toBe('Partner notes.txt');

    // Somebody in the organization who was not invited opens nothing.
    const sam = await apiAs('sam');
    const fileId = guestFilePath.split('/').pop()!;
    expect(await sam.status('get', `/calls/${id}/chat/files/${fileId}`)).toBe(404);

    // Everybody leaves, and the call ends.
    await guest.page.getByRole('button', { name: 'Leave' }).click();
    await endCall(owner, id, [ally.page, olivia.page]);

    // The guest's key opens nothing now.
    const outsider = await request.newContext({ baseURL: BASE_URL });
    const refused = await outsider.get(guestFilePath, { headers: { 'X-Guest-Key': guestKey } });
    expect(refused.status()).toBe(409);
    await outsider.dispose();

    // Alice, invited, opens the files from the call log afterwards.
    await ally.page.goto('/calls');
    await ally.page.getByRole('button', { name: `Show the log of ${title}` }).click();
    const log = ally.page.getByRole('dialog', { name: 'Call log' });
    const logChat = log.getByTestId('call-log-chat');
    await expect(logChat).toBeVisible({ timeout: 15_000 });
    await expect.poll(() => loaded(ally.page, 'whiteboard.png'), { timeout: 15_000 }).toBe(true);
    await expect(logChat.getByRole('button', { name: /^Partner notes\.txt/ })).toBeVisible();
    await shot(ally.page, 'desktop-light-call-log');
    await logChat.getByRole('button', { name: 'Open Quarterly plan.pdf' }).click();
    const later = ally.page.getByRole('dialog', { name: 'Quarterly plan.pdf' });
    await expect(later.getByTestId('pdf-page').first()).toHaveAttribute('data-drawn', 'true', { timeout: 30_000 });

    for (const s of [olivia, ally, guest]) expect(s.problems).toEqual([]);
    await Promise.all([owner.dispose(), alice.dispose(), sam.dispose()]);
  });

  for (const theme of ['light', 'dark'] as const) {
    test(`on a phone in ${theme}, files fit the chat, long names are cut short, and a paste attaches a screenshot`, async ({ as }) => {
      test.setTimeout(150_000);
      const owner = await apiAs('owner');
      const created = await owner.post('/meetings', {
        title: `Phone files ${theme} ${Date.now()}`,
        startsAt: iso(minutesFromNow(10)),
        endsAt: iso(minutesFromNow(40)),
        inviteeIds: [idOf('alice')],
      });
      const id = created.meeting.id as string;

      const olivia = await as('owner', { width: 375, height: 812, theme });
      await joinAsMember(olivia.page, id, true);
      await chatButton(olivia.page).click();
      const panel = chat(olivia.page);
      await expect(panel).toBeVisible();
      const typingAt = await bottomOf(olivia.page);

      // A screenshot pasted into the message box is attached, as in a channel.
      const picture = await whiteboard(olivia.page);
      await olivia.page.evaluate(async (b64) => {
        const bytes = Uint8Array.from(atob(b64), (ch) => ch.charCodeAt(0));
        const data = new DataTransfer();
        data.items.add(new File([bytes], 'image.png', { type: 'image/png' }));
        const box = document.querySelector('[aria-label="Message to everyone in the call"]')!;
        box.dispatchEvent(new ClipboardEvent('paste', { clipboardData: data, bubbles: true, cancelable: true }));
      }, picture.toString('base64'));
      const longName = 'Customer onboarding checklist for the enterprise rollout, final version with comments.pdf';
      await fileInput(olivia.page).setInputFiles({ name: longName, mimeType: 'application/pdf', buffer: onePagePdf('Checklist') });
      await expect(panel.getByRole('list', { name: 'Files to send' }).getByRole('listitem')).toHaveCount(2, { timeout: 20_000 });
      await expect(panel.getByRole('list', { name: 'Files to send' })).toContainText(/Screenshot \d{4}-\d{2}-\d{2}/);
      await shot(olivia.page, `phone-${theme}-staged`);
      // What is about to be sent sits above the message box, which stays where it was.
      expect(await bottomOf(olivia.page)).toBe(typingAt);
      await sendButton(olivia.page).click();

      const sent = panel.getByTestId('meeting-chat-message').last();
      await expect(sent.getByRole('button', { name: `Open ${longName}` })).toBeVisible({ timeout: 15_000 });
      await expect.poll(async () => sent.locator('img').first().evaluate((img: HTMLImageElement) => img.complete && img.naturalWidth > 0), { timeout: 15_000 }).toBe(true);

      // The long name is cut short with an ellipsis, inside the chat, and the page does not scroll sideways. On a
      // phone a name has two lines before it is cut (the attachment chip, stage 6 of Mail), so it overflows downwards.
      const name = sent.getByRole('button', { name: `Open ${longName}` }).locator('span.truncate');
      expect(await name.evaluate((el) => getComputedStyle(el).textOverflow)).toBe('ellipsis');
      expect(await name.evaluate((el) => el.scrollWidth > el.clientWidth || el.scrollHeight > el.clientHeight)).toBe(true);
      expect(await name.evaluate((el) => el.getBoundingClientRect().height <= 2 * parseFloat(getComputedStyle(el).lineHeight) + 1)).toBe(true);
      const bubble = (await sent.boundingBox())!;
      expect(bubble.x).toBeGreaterThanOrEqual(0);
      expect(bubble.x + bubble.width).toBeLessThanOrEqual(375.5);
      for (const el of await sent.getByTestId('meeting-chat-files').locator('> *').all()) {
        const b = (await el.boundingBox())!;
        expect(b.x + b.width).toBeLessThanOrEqual(375.5);
      }
      expect(await olivia.page.evaluate(() => document.documentElement.scrollWidth <= document.documentElement.clientWidth)).toBe(true);
      await shot(olivia.page, `phone-${theme}-sent`);

      // Sent, the files leave the composer, and the message box is where it always was.
      await expect(panel.getByRole('list', { name: 'Files to send' })).toHaveCount(0);
      expect(await bottomOf(olivia.page)).toBe(typingAt);

      expect(olivia.problems).toEqual([]);
      await endCall(owner, id, [olivia.page]);
      await owner.dispose();
    });
  }

  test('in dark mode on a wide screen, the files read well', async ({ as }) => {
    test.setTimeout(120_000);
    const owner = await apiAs('owner');
    const created = await owner.post('/meetings', {
      title: `Dark files ${Date.now()}`,
      startsAt: iso(minutesFromNow(10)),
      endsAt: iso(minutesFromNow(40)),
      inviteeIds: [idOf('alice')],
    });
    const id = created.meeting.id as string;
    const olivia = await as('owner', { theme: 'dark' });
    await joinAsMember(olivia.page, id, true);
    const ally = await as('alice', { theme: 'dark' });
    await joinAsMember(ally.page, id, false);

    // Storage is slow for the spreadsheet, and the connection drops for another file.
    let release = () => {};
    const held = new Promise<void>((resolve) => (release = resolve));
    await olivia.page.route(/\/meetings\/.*X-Amz-/, async (route) => {
      if (route.request().method() !== 'PUT') return route.continue();
      if (route.request().url().includes('broken.png')) return route.abort('failed');
      if (route.request().url().includes('budget.xlsx')) await held;
      return route.continue();
    });

    await chatButton(olivia.page).click();
    const files = chat(olivia.page).getByRole('list', { name: 'Files to send' }).getByRole('listitem');
    await fileInput(olivia.page).setInputFiles([
      { name: 'whiteboard.png', mimeType: 'image/png', buffer: await whiteboard(olivia.page) },
      { name: 'Quarterly plan.pdf', mimeType: 'application/pdf', buffer: onePagePdf('Quarterly plan') },
      { name: 'budget.xlsx', mimeType: 'application/vnd.openxmlformats-officedocument.spreadsheetml.sheet', buffer: Buffer.alloc(48_000, 1) },
    ]);
    // While a file goes up, it says so, and nothing can be sent until it is there.
    const uploading = chat(olivia.page).getByTestId('meeting-chat-uploading');
    await expect(uploading).toContainText('Uploading budget.xlsx', { timeout: 20_000 });
    await expect(files).toHaveCount(2);
    await expect(sendButton(olivia.page)).toBeDisabled();
    await expect(chat(olivia.page).getByRole('button', { name: 'Attach a picture or file' })).toBeDisabled();
    await shot(olivia.page, 'desktop-dark-uploading');
    release();
    await expect(uploading).toHaveCount(0, { timeout: 20_000 });
    await expect(files).toHaveCount(3);
    await expect(sendButton(olivia.page)).toBeEnabled();

    // A file that does not go up is named, in plain words, and the rest stay.
    await fileInput(olivia.page).setInputFiles({ name: 'broken.png', mimeType: 'image/png', buffer: await whiteboard(olivia.page) });
    await expect(chat(olivia.page).getByTestId('meeting-chat-file-problem')).toContainText('Could not add broken.png.', { timeout: 20_000 });
    await expect(files).toHaveCount(3);

    // A file dragged onto the chat is attached, as the paperclip would; the chat says where to let go.
    const drag = (type: 'dragenter' | 'drop') =>
      olivia.page.evaluate((kind) => {
        const w = window as unknown as { __dropped?: DataTransfer };
        if (!w.__dropped) {
          w.__dropped = new DataTransfer();
          w.__dropped.items.add(new File(['Agenda\n'], 'agenda.txt', { type: 'text/plain' }));
        }
        const target = document.querySelector('[data-testid="meeting-chat"] ol')!;
        target.dispatchEvent(new DragEvent(kind, { dataTransfer: w.__dropped, bubbles: true, cancelable: true }));
      }, type);
    await drag('dragenter');
    await expect(chat(olivia.page).getByTestId('meeting-chat-drop')).toHaveText('Drop to share with everyone in the call');
    await drag('drop');
    await expect(chat(olivia.page).getByTestId('meeting-chat-drop')).toHaveCount(0);
    await expect(files).toHaveCount(4, { timeout: 20_000 });
    await shot(olivia.page, 'desktop-dark-staged');
    await sendButton(olivia.page).click();
    await chatButton(ally.page).click();
    const got = chat(ally.page).getByTestId('meeting-chat-message').last();
    await expect(got.getByRole('button', { name: /^budget\.xlsx/ })).toContainText('47 KB', { timeout: 15_000 });
    await expect.poll(() => loaded(ally.page, 'whiteboard.png'), { timeout: 15_000 }).toBe(true);
    await shot(ally.page, 'desktop-dark-received');

    // The card for a file reads on the dark background: its text is light.
    const colour = await got.getByRole('button', { name: /^budget\.xlsx/ }).evaluate((el) => getComputedStyle(el).color);
    const [r, g, b] = colour.match(/\d+/g)!.map(Number);
    expect((r + g + b) / 3).toBeGreaterThan(150);

    expect(olivia.problems).toEqual([]);
    expect(ally.problems).toEqual([]);
    await endCall(owner, id, [ally.page, olivia.page]);
    await owner.dispose();
  });
});
