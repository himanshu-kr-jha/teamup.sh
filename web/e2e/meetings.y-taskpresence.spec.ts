import type { Locator, Page } from '@playwright/test';
import { expect, test, localDay, openTasks } from './support/fixtures';
import { openAvailability } from './support/frame';
import { apiAs, idOf } from './support/meetings';
import { TASKS } from './support/people';

// product-gaps-dec section 5: the assignee's avatar on a board card and on the
// task page wears the same presence dot as chat.
//
// Written before the build, from the spec alone. The dot is the existing
// PresenceDot: role "img", named by its label ("Available", "Busy", "Away",
// "On leave", with the note after it).

const SHOTS = 'test-results/taskpresence';

const boardCard = (page: Page, title: string) => page.getByTestId('task-card').filter({ hasText: title, visible: true }).first();
const dotIn = (scope: Locator) => scope.getByRole('img', { name: /^(Available|Busy|Away|On leave)/ });

/** The board of every task, where the seeded tasks of Pat and Sam are. */
async function openBoard(page: Page) {
  await openTasks(page, '?tab=board');
  await page.getByRole('tablist', { name: 'Views' }).getByRole('tab', { name: /^Everything/ }).click();
  await expect(page.getByTestId('task-card').filter({ visible: true }).first()).toBeVisible();
}

/** The id of a seeded task, by title. */
async function taskId(title: string): Promise<string> {
  const owner = await apiAs('owner');
  try {
    const list: any = await owner.get(`/tasks?search=${encodeURIComponent(title)}`);
    const tasks = list.tasks ?? list.data ?? list;
    return tasks.find((t: any) => t.title === title).id;
  } finally {
    await owner.dispose();
  }
}

test.describe('presence on task assignees', () => {
  test('an assignee\'s presence shows on the board and follows them', async ({ as }) => {
    const pat = await as('pat');
    await pat.page.goto('/chat');
    const olivia = await as('owner');
    await openBoard(olivia.page);
    const card = boardCard(olivia.page, TASKS.patPipeline);
    await expect(dotIn(card)).toHaveAccessibleName(/^Available/, { timeout: 15_000 });

    // Pat's browser closes; once the server counts him gone the dot says so,
    // without Olivia reloading. The roster's coalescing wait is run on her clock.
    await olivia.page.clock.install();
    await pat.page.close({ runBeforeUnload: true });
    await pat.context.close();
    await expect(async () => {
      await olivia.page.clock.runFor(3_000);
      await expect(dotIn(card)).toHaveAccessibleName(/^Away/, { timeout: 500 });
    }).toPass({ timeout: 30_000 });
  });

  test("the task page says the assignee's status in words", async ({ as }) => {
    const pat = await as('pat');
    const note = `Heads down on the pipeline ${Date.now() % 10_000}`;
    await pat.page.goto('/chat');
    await openAvailability(pat.page);
    const dialog = pat.page.getByRole('dialog');
    await dialog.getByRole('button', { name: /^Busy/ }).click();
    await dialog.getByLabel(/^Note/).fill(note);
    await dialog.getByRole('button', { name: 'Save' }).click();
    await expect(dialog).toHaveCount(0);
    try {
      const olivia = await as('owner');
      await olivia.page.goto(`/tasks/${await taskId(TASKS.patPipeline)}`);
      const assignee = olivia.page.getByTestId('prop-assignee');
      const dot = dotIn(assignee);
      await expect(dot).toHaveAccessibleName(new RegExp(`^Busy.*${note}`));
      const colour = await dot.evaluate((el) => getComputedStyle(el).backgroundColor);
      expect(colour, 'the busy dot is red').toMatch(/rgb\((2[0-9]{2}), ([0-9]{1,2}), ([0-9]{1,2})\)/);
      await expect(assignee.getByText(new RegExp(`Busy.*${note}`))).toBeVisible();
    } finally {
      const patApi = await apiAs('pat');
      await patApi.put('/presence/availability', { status: 'available', today: localDay(0) });
      await patApi.dispose();
    }
  });

  test('an assignee on leave shows on leave', async ({ as }) => {
    const sam = await apiAs('sam');
    const leave = await sam.post('/leave', { startsOn: localDay(0), endsOn: localDay(0), note: 'A day off' });
    const max = await apiAs('max');
    await max.post(`/leave/${leave.id}/approve`, {}).catch(() => undefined);
    try {
      const olivia = await as('owner');
      await openBoard(olivia.page);
      for (const title of [TASKS.samCalls, TASKS.samQuote]) {
        await expect(dotIn(boardCard(olivia.page, title))).toHaveAccessibleName(/^On leave/, { timeout: 15_000 });
      }
    } finally {
      // Not Sam's to withdraw: his own approved leave that has begun stays (ErrStarted),
      // and it would leave him on leave for every call after this spec. His manager removes it.
      await max.del(`/leave/${leave.id}`);
      await Promise.all([sam.dispose(), max.dispose()]);
    }
  });

  test('the board reads presence once', async ({ as }) => {
    const owner = await apiAs('owner');
    const unassigned = await owner.post('/tasks', { title: `Nobody's yet ${Date.now() % 100_000}` });
    try {
      const olivia = await as('owner');
      const page = olivia.page;
      let roster = 0;
      let asked: string[] = [];
      page.on('request', (r) => {
        // Presence reads only (the whole organization, or the people shown): the app
        // also PUTs the time zone once per page load, by design.
        const path = new URL(r.url()).pathname;
        // Only the board's own reads. The chat page also reads the people in its
        // conversation list, and on a slow machine that read went out after the
        // wait below, so it was counted with the board's and its people looked read twice.
        const from = r.headers()['referer'] ?? '';
        if (!from || new URL(from).pathname !== '/tasks') return;
        if (r.method() === 'GET' && path === '/api/presence/availability') roster++;
        if (path === '/api/presence/availability/lookup') {
          roster++;
          asked.push(...(JSON.parse(r.postData() ?? '{}').ids ?? []));
        }
      });
      // The chat page reads its own people (Olivia, for the header). On a slow
      // machine that read can go out after the button shows, so wait for it:
      // otherwise the board, a new page load that reads Olivia for its own
      // header, looks like a second read of the same person.
      const chatRead = page.waitForResponse((r) => new URL(r.url()).pathname === '/api/presence/availability/lookup');
      await page.goto('/chat');
      await expect(page.getByRole('button', { name: 'Your account' })).toBeVisible();
      await chatRead;
      // The chat page can read a second time as its conversation list settles
      // (seen on msi: a lookup 0.5 s after the first); let it finish first.
      await page.waitForLoadState('networkidle');
      roster = 0;
      asked = [];
      await openBoard(page);
      const cards = page.getByTestId('task-card').filter({ visible: true });
      await expect(dotIn(boardCard(page, TASKS.patPipeline))).toBeVisible();
      expect(await cards.count()).toBeGreaterThan(3);
      // The people on the cards are read together, a few at a time as the board's
      // columns arrive, each person once: never one request per card.
      expect(roster, 'no presence request per card').toBeLessThan(await cards.count());
      expect(asked.length, 'somebody was read twice').toBe(new Set(asked).size);
      await expect(dotIn(boardCard(page, unassigned.title))).toHaveCount(0);
    } finally {
      await owner.del(`/tasks/${unassigned.id}`).catch(() => undefined);
      await owner.dispose();
    }
  });

  test('presence on a phone, dark', async ({ as }) => {
    const owner = await apiAs('owner');
    const unassigned = await owner.post('/tasks', { title: `Phone nobody ${Date.now() % 100_000}`, dueDate: `${localDay(3)}T12:00:00Z` });
    const assigned = await owner.post('/tasks', { title: `Phone Pat ${Date.now() % 100_000}`, dueDate: `${localDay(3)}T12:00:00Z`, assigneeId: idOf('pat') });
    try {
      const olivia = await as('owner', { phone: 'android', theme: 'dark', width: 375, height: 812 });
      const page = olivia.page;
      await openBoard(page);
      const card = boardCard(page, assigned.title);
      await card.scrollIntoViewIfNeeded();
      const dot = dotIn(card);
      await expect(dot).toBeVisible();

      // On the avatar's bottom right corner, with a ring against the card.
      const avatar = dot.locator('xpath=..'); // the avatar's wrapper
      const [d, a] = [await dot.boundingBox(), await avatar.boundingBox()];
      expect(d!.width).toBeLessThanOrEqual(9);
      expect(d!.x + d!.width).toBeGreaterThanOrEqual(a!.x + a!.width - 3);
      expect(d!.y + d!.height).toBeGreaterThanOrEqual(a!.y + a!.height - 3);
      const ring = await dot.evaluate((el) => getComputedStyle(el).boxShadow);
      expect(ring, 'a ring separates the dot from the card').not.toBe('none');

      // The dot does not grow the row: the same row, measured with the dot and without it.
      // (A row with nobody on it is no baseline: the avatar alone is taller than its date.)
      const footerHeight = () => card.evaluate((el) => el.getBoundingClientRect().height);
      const withDot = await footerHeight();
      const dotNode = (await dot.elementHandle())!; // a hidden dot leaves the role query, so keep the node
      await dotNode.evaluate((el) => ((el as HTMLElement).style.display = 'none'));
      const withoutDot = await footerHeight();
      expect(withDot).toBeLessThanOrEqual(withoutDot + 0.5);
      await dotNode.evaluate((el) => ((el as HTMLElement).style.display = ''));
      await card.screenshot({ path: `${SHOTS}/card-phone-dark.png` });

      await page.goto(`/tasks/${assigned.id}`);
      const pageDot = dotIn(page.getByTestId('prop-assignee'));
      await expect(pageDot).toBeVisible();
      expect(await page.evaluate(() => document.documentElement.scrollWidth <= window.innerWidth + 1)).toBe(true);
      await page.screenshot({ path: `${SHOTS}/task-page-phone-dark.png` });
    } finally {
      await owner.del(`/tasks/${unassigned.id}`).catch(() => undefined);
      await owner.del(`/tasks/${assigned.id}`).catch(() => undefined);
      await owner.dispose();
    }
  });
});
