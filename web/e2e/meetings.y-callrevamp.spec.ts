import type { Page } from '@playwright/test';
import { expect, test } from './support/fixtures';
import { apiAs, createCall, idOf, joinCall } from './support/meetings';

// Round one, ticket 09 (.scratch/ui-revamp/ROUND1.md section 5): one control
// bar under the call, with Leave at its right end; raised hands at its left on
// a laptop and above the people on a phone; on a phone one row of round
// buttons and the rest under More. The call is drawn dark in a light app too.
// Screenshots at 360, 768 and 1280 in light and dark go to E2E_SHOTS_DIR.

const SHOTS = process.env.E2E_SHOTS_DIR ?? 'test-results/callrevamp';
const HEIGHT: Record<number, number> = { 360: 780, 768: 1024, 1280: 800 };
const bar = (page: Page) => page.getByRole('group', { name: 'Call controls' }).last();

async function noSidewaysScroll(page: Page, width: number) {
  const scrollWidth = await page.evaluate(() => document.documentElement.scrollWidth);
  expect(scrollWidth, `nothing scrolls sideways at ${width}px`).toBeLessThanOrEqual(width);
}

test.describe('the call, round one', () => {
  test('one control bar with Leave at its end, at 360, 768 and 1280, in light and dark', async ({ as }) => {
    test.setTimeout(300_000);
    const owner = await apiAs('owner');
    const call = await createCall(owner, `Release 2.14 check ${Date.now() % 1000}`, [idOf('alice'), idOf('max')]);
    const alice = await as('alice');
    const max = await as('max');
    await joinCall(alice.page, call.id);
    await joinCall(max.page, call.id);
    // Alice's hand is up, so the queue shows on everybody's screen.
    await alice.page.getByRole('button', { name: 'Raise your hand' }).click();

    for (const theme of ['light', 'dark'] as const) {
      for (const width of [1280, 768, 360]) {
        const olivia = await as('owner', { width, height: HEIGHT[width], theme });
        const page = olivia.page;
        await joinCall(page, call.id);
        await expect(page.getByTestId('participant-tile')).toHaveCount(3, { timeout: 30_000 });

        // One Leave, at the end of the bar.
        const leave = page.getByRole('button', { name: 'Leave the call' });
        await expect(leave).toHaveCount(1);
        await expect(bar(page).getByRole('button', { name: 'Leave the call' })).toBeVisible();
        const buttons = bar(page).getByRole('button');
        await expect(buttons.last()).toHaveAccessibleName('Leave the call');

        // Round, and big enough for a finger.
        const mic = (await page.getByRole('button', { name: /Turn your microphone (on|off)/ }).boundingBox())!;
        expect(mic.width).toBeGreaterThanOrEqual(44);
        expect(mic.height).toBeGreaterThanOrEqual(44);

        // Drawn dark, whatever the app's theme.
        const frameIsDark = await page.evaluate(() => !!document.querySelector('.dark [data-testid="participant-tile"]'));
        expect(frameIsDark, 'the call is drawn dark').toBe(true);

        if (width < 1024) {
          // Below a laptop the raised hands sit above the people, so the bar never moves.
          await expect(page.getByTestId('hands-strip').getByTestId('hands-chip')).toHaveText(/1 hand raised/);
        }
        if (width < 640) {
          // Five in one row on a phone (PhoneCall): the chat and the rest under More.
          const box = (await bar(page).boundingBox())!;
          expect(box.height, 'the controls are one row').toBeLessThan(64);
          await expect(buttons).toHaveCount(5);
          // You, small in the corner over the others (PhoneCall).
          await expect(page.getByTestId('self-view').getByTestId('participant-tile')).toBeVisible();
          await page.getByRole('button', { name: 'More call controls' }).click();
          const sheet = page.getByRole('dialog', { name: 'More' });
          await expect(sheet.getByRole('button', { name: 'Background effects' })).toBeVisible();
          await expect(sheet.getByTestId('meeting-chat-button')).toBeVisible();
          // Dark as the call, not the app's theme.
          expect(await sheet.evaluate((el) => el.classList.contains('call-surface'))).toBe(true);
          await expect(sheet.getByRole('button', { name: 'Choose a camera' })).toBeVisible();
          await expect(sheet.getByRole('button', { name: 'Change layout' })).toBeVisible();
          await page.waitForTimeout(400); // the sheet slides up
          await page.screenshot({ path: `${SHOTS}/call-more-${width}-${theme}.png` });
          await page.keyboard.press('Escape');
          await expect(sheet).toHaveCount(0);
        } else if (width >= 1024) {
          // The hands chip at the left of the bar, not over the people.
          await expect(bar(page).getByTestId('hands-chip')).toHaveText(/1 hand raised/);
          await expect(page.getByTestId('hands-strip')).toHaveCount(0);
        }
        if (width >= 640) {
          // The People panel, with everybody in the call, beside the chat as a tab.
          await page.getByTestId('people-button').last().click();
          const panel = page.getByTestId('people-panel');
          await expect(panel.getByTestId('people-row')).toHaveCount(3);
          await expect(panel.getByRole('button', { name: 'Add people or invite a guest' })).toBeVisible();
          await page.waitForTimeout(400);
          await page.screenshot({ path: `${SHOTS}/call-people-${width}-${theme}.png` });
          // Meeting info, a tab beside them: the link, the guests and the log.
          await panel.getByRole('tab', { name: 'Meeting info' }).click();
          const info = page.getByTestId('meeting-info');
          await expect(info.getByRole('button', { name: 'Copy the link to this call' })).toBeVisible();
          await expect(info.getByRole('tab', { name: 'Meeting info' })).toHaveAttribute('aria-selected', 'true');
          await page.screenshot({ path: `${SHOTS}/call-info-${width}-${theme}.png` });
          await info.getByRole('button', { name: 'Close the meeting info' }).click();
          await expect(info).toHaveCount(0);
        }
        await expect(page.getByTestId('hand-badge')).toHaveCount(1);

        await noSidewaysScroll(page, width);
        await page.waitForTimeout(500);
        await page.screenshot({ path: `${SHOTS}/call-${width}-${theme}.png` });
        await leave.click();
        await olivia.context.close();
      }
    }
    await owner.dispose();
  });

  test('a shared screen with the strip of cameras beside it', async ({ as }) => {
    test.setTimeout(180_000);
    const owner = await apiAs('owner');
    const call = await createCall(owner, `All hands ${Date.now() % 1000}`, [idOf('alice'), idOf('max')]);
    const alice = await as('alice');
    const max = await as('max');
    await joinCall(alice.page, call.id);
    await joinCall(max.page, call.id);
    await alice.page.getByRole('button', { name: 'Share your screen' }).click();
    await expect(alice.page.getByTestId('presenting-card')).toBeVisible({ timeout: 20_000 });

    for (const theme of ['light', 'dark'] as const) {
      const olivia = await as('owner', { theme });
      await joinCall(olivia.page, call.id);
      await expect(olivia.page.getByTestId('screen-tile')).toBeVisible({ timeout: 30_000 });
      const strip = olivia.page.getByTestId('camera-strip');
      await expect(strip.getByTestId('participant-tile')).toHaveCount(3);
      const stage = (await olivia.page.getByTestId('screen-tile').boundingBox())!;
      const side = (await strip.boundingBox())!;
      expect(side.x, 'the strip is to the right of the screen').toBeGreaterThan(stage.x + stage.width - 1);
      await noSidewaysScroll(olivia.page, 1280);
      await olivia.page.waitForTimeout(500);
      await olivia.page.screenshot({ path: `${SHOTS}/share-1280-${theme}.png` });
      await olivia.page.getByRole('button', { name: 'Leave the call' }).click();
      await olivia.context.close();
    }
    await owner.dispose();
  });

  test('Change layout: Tiled puts a shared screen among the tiles, Spotlight shows one, your own tile can go', async ({ as }) => {
    test.setTimeout(180_000);
    const owner = await apiAs('owner');
    const call = await createCall(owner, `Layouts ${Date.now() % 1000}`, [idOf('alice'), idOf('max')]);
    const alice = await as('alice');
    const max = await as('max');
    await joinCall(alice.page, call.id);
    await joinCall(max.page, call.id);
    await alice.page.getByRole('button', { name: 'Share your screen' }).click();
    await expect(alice.page.getByTestId('presenting-card')).toBeVisible({ timeout: 20_000 });

    const olivia = await as('owner', { theme: 'dark' });
    const page = olivia.page;
    await joinCall(page, call.id);
    await expect(page.getByTestId('camera-strip')).toBeVisible({ timeout: 30_000 });

    await bar(page).getByRole('button', { name: 'More call options' }).click();
    await page.getByRole('menuitem', { name: 'Change layout' }).click();
    const dialog = page.getByRole('dialog', { name: 'Change layout' });
    await expect(dialog.getByRole('radio', { name: /Auto/ })).toBeChecked();
    expect(await dialog.evaluate((el) => el.classList.contains('call-surface'))).toBe(true);

    // Tiled: the screen is a tile like the rest, and the title bar says so.
    await dialog.getByRole('radio', { name: /Tiled/ }).check();
    await expect(page.getByTestId('camera-strip')).toHaveCount(0);
    await expect(page.getByTestId('screen-tile')).toBeVisible();
    await expect(page.getByTestId('participant-tile')).toHaveCount(3);
    await expect(page.getByTestId('layout-note')).toHaveText('Layout: Tiled, 16 tiles');

    // Your own tile can go.
    await dialog.getByRole('checkbox', { name: 'Show my own tile in the grid' }).uncheck();
    await expect(page.getByTestId('participant-tile')).toHaveCount(2);
    await page.waitForTimeout(300);
    await page.screenshot({ path: `${SHOTS}/layout-1280-dark.png` });

    // Spotlight: the screen alone.
    await dialog.getByRole('radio', { name: /Spotlight/ }).check();
    await page.keyboard.press('Escape');
    await expect(dialog).toHaveCount(0);
    await expect(page.getByTestId('screen-tile')).toBeVisible();
    await expect(page.getByTestId('camera-strip')).toHaveCount(0);
    await expect(page.getByTestId('participant-tile')).toHaveCount(0);
    await expect(page.getByTestId('layout-note')).toHaveText('Layout: Spotlight');

    await page.getByRole('button', { name: 'Leave the call' }).click();
    await olivia.context.close();
    await owner.dispose();
  });
});
