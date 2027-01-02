import { expect, test } from './support/fixtures';
import { keyNames } from './support/keys';
import { readState } from './support/people';

// Asked for: what is sent from the message box was not formatted, and pasting
// lost the formatting too; and messages should be shareable with other apps.

test('a message keeps its lines and formatting, typed, pasted or copied out', async ({ as }) => {
  test.setTimeout(90_000);
  const { channelId } = readState();
  const alice = await as('alice');
  const pat = await as('pat');
  await alice.page.goto(`/chat/${channelId}`);
  await pat.page.goto(`/chat/${channelId}`);
  const box = alice.page.getByLabel('Message', { exact: true });
  await expect(box).toBeEnabled();
  const stamp = Date.now();

  // Shift+Enter starts a new line; the marks chat apps use format it.
  await box.click();
  await box.pressSequentially(`Plan ${stamp}: *ship* _friday_ ~monday~ \`make check\``);
  await box.press('Shift+Enter');
  await box.pressSequentially('- one');
  await box.press('Shift+Enter');
  await box.pressSequentially('- two');
  // The box grows with what is written, and the message is not sent yet.
  expect((await box.boundingBox())!.height).toBeGreaterThan(60);
  await box.press('Enter');
  await expect(box).toHaveValue('');

  const sent = pat.page.getByTestId('message').filter({ hasText: `Plan ${stamp}` });
  await expect(sent.locator('strong')).toHaveText('ship');
  await expect(sent.locator('em')).toHaveText('friday');
  await expect(sent.locator('s')).toHaveText('monday');
  await expect(sent.locator('code')).toHaveText('make check');
  await expect(sent.locator('li')).toHaveText(['one', 'two']);
  await sent.screenshot({ path: 'test-results/formatted-message.png' });

  // Formatted text pasted in from a document or a page keeps its formatting.
  await box.click();
  await box.evaluate((el) => {
    const data = new DataTransfer();
    data.setData('text/html', '<p>From the <b>doc</b>, see <a href="https://example.com/spec">the spec</a></p><ol><li>first</li><li>second</li></ol>');
    data.setData('text/plain', 'From the doc, see the spec\nfirst\nsecond');
    el.dispatchEvent(new ClipboardEvent('paste', { clipboardData: data, bubbles: true, cancelable: true }));
  });
  await expect(box).toHaveValue('From the *doc*, see [the spec](https://example.com/spec)\n\n1. first\n2. second');
  await box.press('Enter');
  // The newest: the words are the same every run, and an earlier run's are still in the room.
  const pasted = pat.page.getByTestId('message').filter({ hasText: 'From the doc' }).last();
  await expect(pasted.locator('strong')).toHaveText('doc');
  await expect(pasted.getByRole('link', { name: 'the spec' })).toHaveAttribute('href', 'https://example.com/spec');
  await expect(pasted.locator('ol li')).toHaveText(['first', 'second']);

  // The formatting buttons format what is selected.
  await alice.page.getByRole('button', { name: 'Formatting' }).click();
  await box.fill('make this bold');
  await box.evaluate((el: HTMLTextAreaElement) => el.setSelectionRange(5, 9));
  await alice.page.getByRole('toolbar', { name: 'Formatting' }).getByRole('button', { name: 'Bold' }).click();
  await expect(box).toHaveValue('make *this* bold');
  // And the keys: Ctrl+I on a selection, Cmd+I on a Mac, as the button says.
  const italic = alice.page.getByRole('toolbar', { name: 'Formatting' }).getByRole('button', { name: 'Italic' });
  await expect(italic).toHaveAttribute('title', `Italic (${(await keyNames(alice.page)).mod}+I)`);
  // The button puts the selection back on the next frame (shared/richText/composer.tsx); select only after that,
  // or the frame can land after this and take the selection back to "this".
  await box.evaluate(
    (el: HTMLTextAreaElement) =>
      new Promise<void>((done) =>
        requestAnimationFrame(() =>
          requestAnimationFrame(() => {
            el.setSelectionRange(12, 16);
            done();
          })
        )
      )
  );
  await box.press('ControlOrMeta+i');
  await expect(box).toHaveValue('make *this* _bold_');
  await alice.page.screenshot({ path: 'test-results/formatting-composer.png' });
  // On a phone the bar and the box still fit beside the buttons.
  const phone = await alice.page.context().newPage();
  await phone.setViewportSize({ width: 390, height: 780 });
  await phone.goto(`/chat/${channelId}`);
  const phoneBox = phone.getByLabel('Message', { exact: true });
  await phoneBox.fill('A longer message on a phone, *bold* and _italic_,\nover a few lines\n- one\n- two');
  // On a phone the formatting bar is under the + beside the box.
  await phone.getByRole('button', { name: 'Attach a file' }).click();
  await phone.getByRole('menuitem', { name: 'Formatting' }).click();
  await expect(phone.getByRole('toolbar', { name: 'Formatting' })).toBeVisible();
  expect(await phone.evaluate(() => document.documentElement.scrollWidth)).toBeLessThanOrEqual(390);
  await phone.screenshot({ path: 'test-results/formatting-phone.png' });
  await phone.close();
  await box.fill('');

  // Copied out, a message carries HTML for documents and marks for chat apps.
  await pat.page.context().grantPermissions(['clipboard-read', 'clipboard-write']);
  await sent.hover();
  await pat.page.locator('[data-message-id]', { has: sent }).getByRole('button', { name: 'More actions', exact: true }).click();
  await pat.page.getByRole('menuitem', { name: 'Copy text' }).click();
  await expect(pat.page.getByText('Copied, with its formatting.', { exact: true })).toBeVisible();
  const copied = await pat.page.evaluate(async () => {
    const [item] = await navigator.clipboard.read();
    return { html: await (await item.getType('text/html')).text(), text: await (await item.getType('text/plain')).text() };
  });
  expect(copied.html).toContain('<strong>ship</strong>');
  expect(copied.html).toContain('<ul><li>one</li><li>two</li></ul>');
  expect(copied.text).toBe(`Plan ${stamp}: *ship* _friday_ ~monday~ \`make check\`\n\n- one\n- two`);
});
