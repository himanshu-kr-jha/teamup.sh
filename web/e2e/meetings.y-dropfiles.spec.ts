import { readFileSync } from 'node:fs';
import type { JSHandle, Locator, Page } from '@playwright/test';
import { expect, test } from './support/fixtures';
import { apiAs, idOf } from './support/meetings';
import { PEOPLE, readState } from './support/people';

// The owner's request of 17 December 2026: drag and drop files to upload them,
// in chat and wherever else a file is chosen. A conversation and a task's
// comments take any files and stage them, as the paperclip does; a place that
// takes one picture uses one dropped on it, and names a file of the wrong kind
// rather than ignoring it. A file let go anywhere else is refused, rather than
// the browser leaving the app to open it.

const PICTURE = readFileSync(new URL('./fixtures/picture.png', import.meta.url)).toString('base64');
const NOTES = Buffer.from('Agenda\n1. The roof\n').toString('base64');

type Dropped = { name: string; type: string; base64: string };
const picture = (name: string): Dropped => ({ name, type: 'image/png', base64: PICTURE });
const notes = (name: string): Dropped => ({ name, type: 'text/plain', base64: NOTES });

/** Files as a drag from a folder carries them, built in the page. */
function transfer(page: Page, files: Dropped[]): Promise<JSHandle<DataTransfer>> {
  return page.evaluateHandle((list) => {
    const data = new DataTransfer();
    for (const f of list) {
      const bytes = Uint8Array.from(atob(f.base64), (c) => c.charCodeAt(0));
      data.items.add(new File([bytes], f.name, { type: f.type }));
    }
    return data;
  }, files);
}

/** A drag over an element and the drop on it, as the browser fires them. */
async function dragOnto(target: Locator, dataTransfer: JSHandle<DataTransfer>) {
  await target.dispatchEvent('dragenter', { dataTransfer });
  await target.dispatchEvent('dragover', { dataTransfer });
}
async function dropOnto(target: Locator, dataTransfer: JSHandle<DataTransfer>) {
  await target.dispatchEvent('dragover', { dataTransfer });
  await target.dispatchEvent('drop', { dataTransfer });
}

test('files dropped on a channel conversation are staged for the message, with a cue while dragging', async ({ as }) => {
  const stamp = Date.now();
  const owner = await apiAs('owner');
  const { channelId } = readState();
  try {
    await owner.post(`/channels/${channelId}/messages`, { content: `drop over me ${stamp}`, tempId: `drop-${stamp}` });
    const { page } = await as('owner');
    await page.goto(`/chat/${channelId}`);
    const message = page.getByText(`drop over me ${stamp}`);
    const box = page.getByRole('textbox', { name: /Message/ }).first();
    await expect(message).toBeVisible();

    const data = await transfer(page, [picture('dropped-roof.png'), notes('dropped-notes.txt')]);
    const overlay = page.getByTestId('chat-drop');

    // Over the messages: the conversation says where the files are going.
    await dragOnto(message, data);
    await expect(overlay).toHaveText('Drop to attach to your message in #e2e-room');
    await page.screenshot({ path: 'test-results/drop-chat-dragging.png' });

    // On to the message box and off the message: still one drag over one conversation.
    await dragOnto(box, data);
    await message.dispatchEvent('dragleave', { dataTransfer: data });
    await expect(overlay).toBeVisible();

    // Let go on the message box: staged, not sent, and the cue is gone.
    await dropOnto(box, data);
    await expect(overlay).toHaveCount(0);
    await expect(page.getByRole('button', { name: 'Preview dropped-roof.png' })).toBeVisible({ timeout: 30_000 });
    await expect(page.getByRole('button', { name: 'Preview dropped-notes.txt' })).toBeVisible({ timeout: 30_000 });
    await expect(box).toHaveValue('');
    await expect(page).toHaveURL(new RegExp(`/chat/${channelId}`));

    await box.fill(`dropped ${stamp}`);
    await page.getByRole('button', { name: 'Send', exact: true }).click();
    const sent = page.getByText(`dropped ${stamp}`).locator('xpath=ancestor::div[.//img][1]');
    await expect(sent.getByRole('button', { name: /^Open dropped-roof\.png$/ }).first()).toBeVisible({ timeout: 15_000 });
  } finally {
    await owner.dispose();
  }
});

test('a direct message names its person while dragging, and fits a phone in the dark', async ({ as }) => {
  const owner = await apiAs('owner');
  try {
    const dm = await owner.post('/channels/direct', { userId: idOf('alice') });
    const { page } = await as('owner', { phone: 'android', theme: 'dark' });
    await page.goto(`/chat/${dm.id}`);
    const box = page.getByRole('textbox', { name: /Message/ }).first();
    await expect(box).toBeVisible();

    const data = await transfer(page, [notes('for-alice.txt')]);
    await dragOnto(box, data);
    const overlay = page.getByTestId('chat-drop');
    await expect(overlay).toHaveText(`Drop to attach to your message to ${PEOPLE.alice.name}`);
    // Inside the screen, with nothing to scroll sideways.
    const where = (await overlay.boundingBox())!;
    const width = page.viewportSize()!.width;
    expect(where.x).toBeGreaterThanOrEqual(0);
    expect(where.x + where.width).toBeLessThanOrEqual(width);
    await page.screenshot({ path: 'test-results/drop-dm-phone-dark.png' });

    // Taken back off the conversation: the cue goes, and nothing is attached.
    await box.dispatchEvent('dragleave', { dataTransfer: data });
    await expect(overlay).toHaveCount(0);
    await expect(page.getByRole('button', { name: 'Preview for-alice.txt' })).toHaveCount(0);
  } finally {
    await owner.dispose();
  }
});

test("files dropped on a task's comments open the comment box and are attached to the comment", async ({ as }) => {
  const owner = await apiAs('owner');
  const task = await owner.post('/tasks', { title: `Dropped on ${Date.now()}`, assigneeId: idOf('alice') });
  try {
    const { page } = await as('owner');
    await page.goto(`/tasks/${task.id}`);
    const comments = page.getByTestId('task-comments');
    await expect(comments).toBeVisible();
    // The comment box is closed to begin with.
    await expect(page.getByRole('textbox', { name: 'Comment' })).toHaveCount(0);

    const data = await transfer(page, [picture('site-photo.png')]);
    await dragOnto(comments.getByRole('tab', { name: /^Comments/ }), data);
    const overlay = page.getByTestId('task-comment-drop');
    await expect(overlay).toHaveText(new RegExp(`^Drop to attach to your comment on ${task.key ?? 'this task'}$`));
    await dropOnto(comments.getByRole('tab', { name: /^Comments/ }), data);
    await expect(overlay).toHaveCount(0);

    const box = page.getByRole('textbox', { name: 'Comment' });
    await expect(box).toBeVisible();
    await expect(page.getByRole('button', { name: 'Preview site-photo.png' })).toBeVisible({ timeout: 30_000 });

    // A second drop, on the open box this time, adds to the same comment.
    await dropOnto(box, await transfer(page, [notes('measurements.txt')]));
    await expect(page.getByRole('button', { name: 'Preview measurements.txt' })).toBeVisible({ timeout: 30_000 });

    await box.fill('the site, as I found it');
    await page.getByRole('button', { name: 'Post comment' }).click();
    // The activity list repeats the comment's words, so look only among the comments.
    const comment = comments.locator('li', { hasText: 'the site, as I found it' });
    await expect(comment.getByRole('button', { name: /^Open site-photo\.png$/ }).first()).toBeVisible({ timeout: 15_000 });
    await expect(comment).toContainText('measurements.txt');
  } finally {
    await owner.del(`/tasks/${task.id}`).catch(() => {});
    await owner.dispose();
  }
});

test('a file that is not a picture, dropped on the profile picture, is named and left out', async ({ as }) => {
  const { page } = await as('pat');
  await page.goto('/settings?tab=profile');
  const zone = page.getByTestId('profile-picture');
  const before = await zone.getByRole('button', { name: /^(Upload|Change) picture$/ }).textContent();

  const data = await transfer(page, [notes('notes.txt')]);
  await dragOnto(zone, data);
  await expect(page.getByTestId('profile-picture-drop')).toHaveText('Drop a picture to use it');
  await dropOnto(zone, data);
  await expect(page.getByTestId('profile-picture-drop')).toHaveCount(0);
  const said = page.getByTestId('profile-picture-message');
  await expect(said).toHaveText('"notes.txt" cannot be used here: drop a picture, such as a photo.');
  await expect(said).toHaveAttribute('role', 'alert');
  // Nothing changed.
  await expect(zone.getByRole('button', { name: /^(Upload|Change) picture$/ })).toHaveText(before!);
  await expect(page).toHaveURL(/\/settings/);
});

test('a picture dropped on the profile picture becomes it; with several, the first is used and that is said', async ({ as }) => {
  const { page } = await as('pat');
  await page.goto('/settings?tab=profile');
  const zone = page.getByTestId('profile-picture');
  // From no picture, whatever an earlier run left.
  const remove = zone.getByRole('button', { name: 'Remove' });
  if (await remove.isVisible()) {
    await remove.click();
    await expect(zone.getByRole('button', { name: 'Upload picture' })).toBeVisible({ timeout: 30_000 });
  }
  try {
    const data = await transfer(page, [picture('me.png'), notes('also.txt')]);
    await dragOnto(zone, data);
    await dropOnto(zone, data);
    await expect(zone.getByRole('button', { name: 'Change picture' })).toBeVisible({ timeout: 30_000 });
    await expect(page.getByTestId('profile-picture-message')).toHaveText('"me.png" was used. Only one file goes here, so the other one was left out.');
    const img = zone.getByRole('img', { name: `${PEOPLE.pat.name}'s picture` }).first();
    await expect.poll(() => img.evaluate((el: HTMLImageElement) => el.complete && el.naturalWidth > 0)).toBe(true);
  } finally {
    await zone.getByRole('button', { name: 'Remove' }).click();
    await expect(zone.getByRole('button', { name: 'Upload picture' })).toBeVisible({ timeout: 30_000 });
  }
});

test('a file let go where nothing takes one is refused, and dragged words are left alone', async ({ as }) => {
  const { page } = await as('pat');
  await page.goto('/settings?tab=profile');
  await expect(page.getByTestId('profile-picture')).toBeVisible();
  const outcome = await page.evaluate(() => {
    const fire = (type: string, data: DataTransfer, target: Element) => {
      const event = new DragEvent(type, { dataTransfer: data, bubbles: true, cancelable: true });
      target.dispatchEvent(event);
      return event;
    };
    const file = new DataTransfer();
    file.items.add(new File(['x'], 'stray.txt', { type: 'text/plain' }));
    const words = new DataTransfer();
    words.setData('text/plain', 'some words');
    const heading = document.querySelector('h1, h2') ?? document.body;
    const over = fire('dragover', file, heading);
    return {
      fileOverRefused: over.defaultPrevented && file.dropEffect === 'none',
      fileDropStopped: fire('drop', file, heading).defaultPrevented,
      wordsOverLeft: !fire('dragover', words, heading).defaultPrevented,
      wordsDropLeft: !fire('drop', words, heading).defaultPrevented,
    };
  });
  expect(outcome).toEqual({ fileOverRefused: true, fileDropStopped: true, wordsOverLeft: true, wordsDropLeft: true });
  await expect(page).toHaveURL(/\/settings/);
});
