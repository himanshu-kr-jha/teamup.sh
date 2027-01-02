import type { Page } from '@playwright/test';
import { expect, test } from './support/fixtures';
import { apiAs } from './support/meetings';

// Channel names are slugs, like team-design. The new-channel and rename boxes
// convert as the person types, say under the box what the name will be, and
// the server refuses anything else in the same words the browser uses.

const SHOTS = 'test-results/channel-names';
const stamp = () => `${Date.now() % 1_000_000}`;

async function openNewChannel(page: Page) {
  await page.goto('/chat');
  await page.getByRole('button', { name: 'New conversation' }).click();
  await page.getByRole('menuitem', { name: 'New channel' }).click();
  const dialog = page.getByRole('dialog');
  await expect(dialog.getByLabel('Name')).toBeVisible();
  return dialog;
}

const LOOKS = [
  { tag: 'desktop-light', theme: 'light' as const, width: 1280, height: 800, phone: undefined },
  { tag: 'desktop-dark', theme: 'dark' as const, width: 1280, height: 800, phone: undefined },
  { tag: 'phone-light', theme: 'light' as const, width: 360, height: 740, phone: 'android' as const },
  { tag: 'phone-dark', theme: 'dark' as const, width: 360, height: 740, phone: 'android' as const },
];

test.describe('channel names like team-design', () => {
  test('a name typed with capitals and spaces is made a slug as it is typed, and the channel is made with it', async ({ as }) => {
    const olivia = await as('owner');
    const page = olivia.page;
    const dialog = await openNewChannel(page);
    const name = dialog.getByLabel('Name');
    const n = stamp();

    await name.pressSequentially(`Team Design ${n}`);
    await expect(name).toHaveValue(`team-design-${n}`);
    await expect(dialog.getByText(`Will be created as #team-design-${n}`)).toBeVisible();

    // A hyphen at the end stays while typing, and goes when it is sent.
    await name.pressSequentially(' ');
    await expect(name).toHaveValue(`team-design-${n}-`);
    await expect(dialog.getByText(`Will be created as #team-design-${n}`, { exact: true })).toBeVisible();

    // Typing in the middle keeps the caret where it was.
    // (Home does not move the caret on a Mac, so it is put after "team-" directly.)
    await name.evaluate((el: HTMLInputElement) => el.setSelectionRange(5, 5));
    await name.pressSequentially('Big X');
    await expect(name).toHaveValue(`team-big-xdesign-${n}-`);
    await expect(name).toHaveJSProperty('selectionStart', 10);

    await dialog.getByRole('button', { name: 'Create channel' }).click();
    await expect(dialog).toBeHidden();
    await expect(page.getByRole('textbox', { name: 'Message', exact: true })).toHaveAttribute('placeholder', `Message #team-big-xdesign-${n}`);
  });

  test('the server refuses a name that is not a slug, in the words the box would use', async () => {
    const owner = await apiAs('owner');
    const res = await owner.ctx.post('/api/channels', { data: { type: 'group', name: 'Team Design' } });
    expect(res.status()).toBe(400);
    const body = await res.json();
    expect(body.fields.name).toBe('Use lowercase letters, numbers and hyphens, like team-design.');
    await owner.dispose();
  });

  test('a channel admin renames a channel from its settings, converted the same way', async ({ as }) => {
    const owner = await apiAs('owner');
    const before = `rename-me-${stamp()}`;
    const made = await owner.post('/channels', { type: 'group', name: before });
    await owner.dispose();

    const olivia = await as('owner');
    const page = olivia.page;
    await page.goto(`/chat/${made.id}`);
    await page.getByRole('button', { name: 'Channel details' }).click();
    const settings = page.getByRole('dialog');
    await expect(settings.getByRole('heading', { name: before })).toBeVisible();
    await settings.getByRole('button', { name: 'Rename the channel' }).click();

    const dialog = page.getByRole('dialog', { name: 'Rename channel' });
    const name = dialog.getByLabel('Name');
    await expect(name).toHaveValue(before);
    const rename = dialog.getByRole('button', { name: 'Rename' });
    await expect(rename).toBeDisabled();

    const after = `Design Review ${stamp()}!`;
    const slug = after.toLowerCase().replace(/[^a-z0-9]+/g, '-').replace(/-+$/, '');
    await name.fill('');
    await name.pressSequentially(after);
    await expect(name).toHaveValue(`${slug}-`);
    await expect(dialog.getByText(`Will be renamed to #${slug}`, { exact: true })).toBeVisible();
    await rename.click();
    await expect(dialog).toBeHidden();
    await expect(page.getByRole('dialog').getByRole('heading', { name: slug })).toBeVisible();
  });

  for (const look of LOOKS) {
    test(`the boxes look right, ${look.tag}`, async ({ as }) => {
      const olivia = await as('owner', { theme: look.theme, width: look.width, height: look.height, phone: look.phone });
      const page = olivia.page;
      const dialog = await openNewChannel(page);
      const name = dialog.getByLabel('Name');
      await name.pressSequentially('Proj: Q4 Launch Planning');
      await expect(name).toHaveValue('proj-q4-launch-planning');
      const hint = dialog.getByText('Will be created as #proj-q4-launch-planning');
      await expect(hint).toBeVisible();
      // The line sits under the box, inside the dialog, and nothing runs off the page.
      const [box, line, d] = [await name.boundingBox(), await hint.boundingBox(), await dialog.boundingBox()];
      expect(line!.y).toBeGreaterThanOrEqual(box!.y + box!.height - 1);
      expect(line!.x + line!.width).toBeLessThanOrEqual(d!.x + d!.width + 1);
      expect(await page.evaluate(() => document.documentElement.scrollWidth <= window.innerWidth + 1)).toBe(true);
      await page.screenshot({ path: `${SHOTS}/new-channel-${look.tag}.png` });

      await name.fill('x'.repeat(81));
      await expect(dialog.getByText('At most 80 characters.')).toBeVisible();
      await expect(dialog.getByText(/Will be created as/)).toHaveCount(0);
      await page.screenshot({ path: `${SHOTS}/new-channel-too-long-${look.tag}.png` });
      await page.keyboard.press('Escape');

      // The rename box, from the settings of the seeded channel.
      const api = await apiAs('owner');
      const channels = (await api.get('/channels')) as any;
      await api.dispose();
      const room = (channels.channels ?? channels).find((c: any) => c.name === 'e2e-room');
      await page.goto(`/chat/${room.id}`);
      await page.getByRole('button', { name: 'Channel details' }).click();
      const settings = page.getByRole('dialog');
      const pencil = settings.getByRole('button', { name: 'Rename the channel' });
      await expect(pencil).toBeVisible();
      // The pencil sits beside the name, clear of the close button.
      const [p, close] = [await pencil.boundingBox(), await settings.getByRole('button', { name: 'Close' }).boundingBox()];
      expect(p!.x + p!.width).toBeLessThanOrEqual(close!.x + 1);
      await page.screenshot({ path: `${SHOTS}/settings-${look.tag}.png` });
      await pencil.click();
      const renaming = page.getByRole('dialog', { name: 'Rename channel' });
      const box2 = renaming.getByLabel('Name');
      await box2.fill('');
      await box2.pressSequentially('E2E Room Two');
      await expect(renaming.getByText('Will be renamed to #e2e-room-two')).toBeVisible();
      await page.screenshot({ path: `${SHOTS}/rename-${look.tag}.png` });
      // Not renamed: other specs use the seeded channel's name.
    });
  }
});
