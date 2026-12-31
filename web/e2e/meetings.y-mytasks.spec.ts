import { expect, openTasks, test } from './support/fixtures';
import { apiAs, idOf } from './support/meetings';
import { lookOf } from './support/mineLook';

// Reported: a manager's "My tasks" showed the work they had handed to their
// people, as if it were theirs. Then the owner asked (17 November 2026) to see
// every kind of their own together. So "All of mine" lists them all, each card
// saying how it is yours, and "Assigned to me" is still only yours to do.
test.describe('my tasks', () => {
  const stamp = Date.now();
  const handedOut = `Handed to Alice ${stamp}`;
  const notYetGiven = `Not given to anybody ${stamp}`;
  const given = `Given to Mia ${stamp}`;
  const followed = `Mia follows ${stamp}`;
  const made: string[] = [];

  test.beforeAll(async () => {
    const mia = await apiAs('mia');
    const owner = await apiAs('owner');
    made.push((await mia.post('/tasks', { title: handedOut, assigneeId: idOf('alice') })).id);
    made.push((await mia.post('/tasks', { title: notYetGiven })).id);
    made.push((await owner.post('/tasks', { title: given, assigneeId: idOf('mia') })).id);
    const watched = await owner.post('/tasks', { title: followed, assigneeId: idOf('alice') });
    made.push(watched.id);
    await owner.post(`/tasks/${watched.id}/watchers`, { userId: idOf('mia') });
    await Promise.all([mia.dispose(), owner.dispose()]);
  });

  test.afterAll(async () => {
    const owner = await apiAs('owner');
    for (const id of made) await owner.del(`/tasks/${id}`).catch(() => {});
    await owner.dispose();
  });

  for (const phone of [false, true]) {
    test(`a manager's own list is their own work, and what they handed out is apart${phone ? ', on a phone' : ''}`, async ({ as }) => {
      const mia = await as('mia', phone ? { phone: 'android' } : {});
      // A manager starts on My team (29 December 2026); this is My tasks.
      await openTasks(mia.page, '?view=mine');
      const card = (title: string) => mia.page.getByRole('link', { name: title });

      // Phones show one column at a time; these are all to do.
      await expect(mia.page.getByRole('tablist', { name: 'Views' }).getByRole('tab', { name: /^My tasks/ })).toHaveAttribute('aria-selected', 'true');
      // Which of hers, in the Filter menu.
      const which = async (option?: string) => {
        await mia.page.getByTestId('board-filter').click();
        await mia.page.getByRole('menuitem', { name: /^Mine as/ }).click();
        if (!option) return;
        await mia.page.getByRole('option', { name: option, exact: true }).click();
        await mia.page.keyboard.press('Escape');
        await expect(mia.page.getByRole('menu', { name: 'Filter by' })).toHaveCount(0);
      };
      const chip = mia.page.getByTestId('filter-chip');
      const marks = (title: string) =>
        mia.page.getByTestId('task-card').filter({ has: card(title) }).getByTestId('task-mine');

      // All of mine, each saying how when it is not simply assigned.
      await which();
      // Followers are "Following", as on the task's own page.
      await expect(mia.page.getByRole('option', { name: 'Following' })).toBeVisible();
      await expect(mia.page.getByRole('option', { name: 'Added to' })).toHaveCount(0);
      await expect(mia.page.getByRole('option', { name: 'All of mine' })).toHaveAttribute('aria-selected', 'true');
      await mia.page.keyboard.press('Escape');
      await mia.page.keyboard.press('Escape');
      // Assigned is what most of My tasks is, so a card says only the other ways it is hers.
      await expect(card(given)).toBeVisible();
      await expect(marks(given)).toHaveCount(0);
      await expect(marks(notYetGiven)).toHaveCount(0);
      await expect(marks(handedOut)).toHaveText(['Created by you']);
      await expect(marks(followed)).toHaveText(['Following']);
      // Every card here is hers, so none is painted as hers.
      for (const title of [given, notYetGiven, handedOut, followed]) {
        const look = await lookOf(mia.page.getByTestId('task-card').filter({ has: card(title) }));
        expect(look.stripe, `${title}: no stripe on My tasks`).toBeNull();
      }
      const plain = await lookOf(mia.page.getByTestId('task-card').filter({ has: card(notYetGiven) }));
      expect(plain.background.map((v, i) => Math.abs(v - plain.card[i]) <= 1), `no tint on My tasks (${plain.background} vs ${plain.card})`).toEqual([true, true, true]);
      await mia.page.screenshot({ path: `test-results/my-tasks-all-${phone ? 'phone' : 'desktop'}.png` });

      // Only what is hers to do.
      await which('Assigned to me');
      await expect(chip).toHaveText([/Mine:\s*Assigned to me/]);
      await expect(card(given)).toBeVisible();
      await expect(card(notYetGiven), 'raised and not handed out is still hers to do').toBeVisible();
      await expect(card(handedOut), "Alice's task is not Mia's").toHaveCount(0);
      await expect(card(followed)).toHaveCount(0);
      await expect(mia.page.getByTestId('task-mine')).toHaveCount(0);

      await which('Created by me');
      await expect(card(handedOut)).toBeVisible();
      await expect(card(given)).toHaveCount(0);
      await expect(card(notYetGiven)).toHaveCount(0);

      // The choice is kept for next time.
      await mia.page.reload();
      await expect(chip).toHaveText([/Mine:\s*Created by me/]);
      await expect(card(handedOut)).toBeVisible();
      await mia.page.screenshot({ path: `test-results/my-tasks-${phone ? 'phone' : 'desktop'}.png` });

      // And with the rest of her team's work.
      await mia.page.getByRole('tablist', { name: 'Views' }).getByRole('tab', { name: /^My team/ }).click();
      await expect(card(handedOut)).toBeVisible();
      await expect(chip).toHaveCount(0);
    });
  }
});
